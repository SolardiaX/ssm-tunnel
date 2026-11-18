// Package auth 识别 ~/.aws/config 里的 profile 类型并负责登录（设计文档 4.2）。
//
// 允许 SSO、credential_process，以及以它们为源（或带 mfa_serial）的 AssumeRole；
// 静态密钥 profile 灰显并写明原因，不隐藏。不保存任何凭证。
// 静默续期失败只发通知，不自动打开浏览器。不做定时过期提醒。
package auth
