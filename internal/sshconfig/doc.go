// Package sshconfig 生成只含数据的 ~/.ssh/ssm-tunnel/ssh_config 片段（设计文档 4.10.2）。
//
// 只允许 Host、HostName、Port、User、IdentityFile、IdentitiesOnly、HostKeyAlias、HashKnownHosts
// 和注释；生成后逐行用正则复检，不符合就拒绝写入。首行没有"自动生成"标记时拒绝覆盖。
// 不修改用户的 ~/.ssh/config。
package sshconfig
