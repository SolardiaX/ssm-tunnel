// Package relay 是纯字节双向转发（设计文档 4.5「转发层的实现要点」）。
//
//   - 必须等两个方向都结束，保留 SSH 半关闭；用 interface{ CloseWrite() error } 断言。
//   - 结果 channel 容量等于生产者数量，避免 goroutine 泄漏。
//   - accept 循环只在 net.ErrClosed 或 ctx 取消时退出，其余错误带退避 continue。
//   - 转发层不设超时；上游 dial 超时要短，失败立刻关客户端。
//   - 不读客户端的任何字节。
package relay
