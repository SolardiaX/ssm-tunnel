package knownhosts

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strings"

	"ssm-tunnel/internal/atomicfile"
)

// BackupSuffix 是清理前备份文件的后缀，只保留最近一份。
const BackupSuffix = ".ssm-tunnel-bak"

var reInstanceID = regexp.MustCompile(`^i-[0-9a-f]{8,17}$`)

// Entry 是 known_hosts 里一条将被删除的记录。
type Entry struct {
	Line    int    // 行号，从 1 开始
	Host    string // 实例 ID
	KeyType string // 例如 ssh-ed25519
}

// Plan 是一次清理的预览：哪些行会被删，以及有多少条哈希条目 app 无法判断归属。
type Plan struct {
	Remove []Entry
	Hashed int
	out    []byte
}

// Prepare 计算从 data 里删掉 ids 对应条目后的内容，不写任何文件。
//
// 只删首字段**完整等于**某个实例 ID 的行；注释、空行、@cert-authority / @revoked、
// 多主机条目（i-xxx,other）、哈希条目都原样保留，行序和换行符也不变。
func Prepare(data []byte, ids []string) (*Plan, error) {
	want := map[string]bool{}
	for _, id := range ids {
		if !reInstanceID.MatchString(id) {
			return nil, fmt.Errorf("%q 不是实例 ID，拒绝处理", id)
		}
		want[id] = true
	}
	p := &Plan{}
	var out bytes.Buffer
	for i, line := range bytes.SplitAfter(data, []byte("\n")) {
		if len(line) == 0 {
			continue
		}
		fields := strings.Fields(string(line))
		if len(fields) > 0 && !strings.HasPrefix(fields[0], "#") {
			host := fields[0]
			if strings.HasPrefix(host, "|1|") {
				p.Hashed++
			} else if want[host] {
				e := Entry{Line: i + 1, Host: host}
				if len(fields) > 1 {
					e.KeyType = fields[1]
				}
				p.Remove = append(p.Remove, e)
				continue
			}
		}
		out.Write(line)
	}
	p.out = out.Bytes()
	return p, nil
}

// Forget 从 path 指向的 known_hosts 里删掉 ids 对应的条目，返回实际执行的计划。
//
// 调用方必须持有共享状态锁（filelock），因为 serve 和 CLI 都可能改这个文件（4.9）。
// 有条目要删时，先把原文件复制到 path+BackupSuffix，再原子替换，保持原有权限和属主。
// 文件不存在或没有要删的条目时不写任何文件。不调用 ssh-keygen -R。
func Forget(path string, ids []string) (*Plan, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return &Plan{}, nil
	}
	if err != nil {
		return nil, err
	}
	p, err := Prepare(data, ids)
	if err != nil {
		return nil, err
	}
	if len(p.Remove) == 0 {
		return p, nil
	}
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if err := atomicfile.Write(path+BackupSuffix, data, fi.Mode().Perm()); err != nil {
		return nil, fmt.Errorf("备份 known_hosts：%w", err)
	}
	if err := atomicfile.WritePreserving(path, p.out, 0o600); err != nil {
		return nil, err
	}
	return p, nil
}
