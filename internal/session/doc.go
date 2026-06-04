// Package session 提供 Token / Session 数据结构与全局注册表。
//
// 核心索引：byID / byToken / bySubdomain / byPort，读多写少使用 sync.RWMutex。
// 时长策略优先级：token.DefaultDuration > 全局默认；0 表示不过期。
package session
