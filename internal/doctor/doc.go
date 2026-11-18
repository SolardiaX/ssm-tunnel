// Package doctor 实现启动自检（设计文档 4.9、`ssmt doctor`）。
//
// 检查 session-manager-plugin 是否存在及版本范围、aws CLI v2（仅 SSO 登录需要）、
// 配置合法性、端口占用（覆盖 127.0.0.1 和 ::1）、已记住的 AccessDenied。
package doctor
