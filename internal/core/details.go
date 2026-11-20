package core

import (
	"context"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/aws/aws-sdk-go-v2/service/ssm"

	"ssm-tunnel/internal/auth"
)

// DetailsView 是"详情"窗口的内容（4.4）。不含任何凭证或密码。
type DetailsView struct {
	Tunnel   TunnelStatus    `json:"tunnel"`
	Kind     string          `json:"kind"` // ssh / rdp / port
	Profile  string          `json:"profile"`
	Region   string          `json:"region"`
	Account  string          `json:"accountId,omitempty"` // 已登录时才有
	Target   string          `json:"target"`
	Remote   int             `json:"remotePort"`
	OSUser   string          `json:"osUser,omitempty"`
	Idle     int             `json:"idleTimeoutSeconds"` // 0 表示 app 不自动断开
	Instance *InstanceInfo   `json:"instance,omitempty"` // 没查过时为 nil
	Detail   *InstanceDetail `json:"detail,omitempty"`
	// CheckedAt 是实例信息的查询时间，界面显示"查询于 3 分钟前"。
	CheckedAt time.Time `json:"checkedAt,omitzero"`
}

// DetailRefreshMin 是同一条隧道两次手动刷新之间的最短间隔：狂点"刷新"也不会反复调用 AWS。
const DetailRefreshMin = 10 * time.Second

var detailMu sync.Mutex

// Details 返回一条隧道的详情。refresh 为 true 时先重新查询这台实例（受 DetailRefreshMin 限制）。
func (m *Manager) Details(ctx context.Context, id string, refresh bool) (*DetailsView, error) {
	_, t, err := m.tunnelByID(id)
	if err != nil {
		return nil, err
	}
	if refresh {
		if err := m.refreshOne(ctx, id); err != nil {
			return nil, err
		}
	}
	v := &DetailsView{Kind: "port", Profile: t.Profile, Region: t.Region, Target: t.Target, Remote: t.RemotePort,
		Idle: int(t.IdleTimeout / time.Second)}
	switch {
	case t.SSH != nil:
		v.Kind, v.OSUser = "ssh", t.SSH.OSUser
	case t.RDP != nil:
		v.Kind, v.OSUser = "rdp", t.RDP.OSUser
	}
	for _, s := range m.Snapshot().Tunnels {
		if s.ID == id {
			v.Tunnel = s
		}
	}
	m.mu.Lock()
	if info, ok := m.instances[id]; ok {
		info := info
		v.Instance, v.Detail, v.CheckedAt = &info, info.Detail, info.CheckedAt
	}
	if ident := m.identities[t.Profile]; ident != nil {
		v.Account = ident.Account
	}
	if s, ok := m.status[id]; ok && s.RDPUser != "" && v.Kind == "rdp" {
		v.OSUser = s.RDPUser
	}
	m.mu.Unlock()
	return v, nil
}

// refreshOne 只查询这一台实例，更新缓存并通知界面。凭证无效时返回 CredentialsError，界面据此提示登录。
func (m *Manager) refreshOne(ctx context.Context, id string) error {
	_, t, err := m.tunnelByID(id)
	if err != nil {
		return err
	}
	detailMu.Lock()
	defer detailMu.Unlock()
	m.mu.Lock()
	last := m.instances[id].CheckedAt
	m.mu.Unlock()
	if time.Since(last) < DetailRefreshMin {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	awsCfg, err := auth.LoadConfig(cctx, t.Profile, t.Region)
	if err != nil {
		return &CredentialsError{Profile: t.Profile, Err: err}
	}
	got, err := FetchInstances(cctx, InstanceAPIs{EC2: ec2.NewFromConfig(awsCfg), SSM: ssm.NewFromConfig(awsCfg)}, []string{t.Target})
	if err != nil {
		// 查询失败时补验一次身份：凭证失效就让界面提示登录，而不是只显示一串 SDK 错误（和连接时的做法一样）。
		if p, ok := auth.Find(m.env.Profiles, t.Profile); ok {
			if _, ierr := auth.CheckIdentity(cctx, p); ierr != nil {
				return &CredentialsError{Profile: t.Profile, Err: ierr}
			}
		}
		return err
	}
	if info, ok := got[t.Target]; ok {
		m.mu.Lock()
		m.instances[id] = info
		m.mu.Unlock()
		m.emitAll()
	}
	return nil
}
