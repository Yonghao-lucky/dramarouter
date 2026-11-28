package request_record_setting

import (
	"sync/atomic"

	"github.com/QuantumNous/new-api/setting/config"
)

// RequestRecordSetting 请求记录配置。默认关闭：部署到任何服务器都不会自动开始记录，
// 由 root 在「系统设置 → 维护 → 请求记录」手动开启。
type RequestRecordSetting struct {
	// Enabled 是否启用请求记录
	Enabled bool `json:"enabled"`
	// RecordResponseBody 是否记录响应正文（上游原文与返回客户的内容）
	RecordResponseBody bool `json:"record_response_body"`
	// RetentionDays 保留天数
	RetentionDays int `json:"retention_days"`
	// MaxTotalGB 存储上限（GB），超出后从最旧的开始删除
	MaxTotalGB int `json:"max_total_gb"`
	// MinFreeDiskGB 磁盘剩余空间低于该值时暂停写入（GB）
	MinFreeDiskGB int `json:"min_free_disk_gb"`
	// MaxBodyMB 单个正文上限（MB），超出时保留首尾
	MaxBodyMB int `json:"max_body_mb"`
	// MemoryBudgetMB 正在记录中的请求占用内存的总预算（MB）
	MemoryBudgetMB int `json:"memory_budget_mb"`
	// RedactHeaders 请求头脱敏，只保留敏感头的前 8 位
	RedactHeaders bool `json:"redact_headers"`
}

const (
	MinRetentionDays = 1
	MaxRetentionDays = 90
	MinMaxTotalGB    = 1
	MaxMaxTotalGB    = 10240
	MinMaxBodyMB     = 1
	MaxMaxBodyMB     = 64
	MinMemoryBudget  = 64
	MaxMemoryBudget  = 8192
	MaxMinFreeDiskGB = 2048
)

var requestRecordSetting = RequestRecordSetting{
	Enabled:            false,
	RecordResponseBody: true,
	RetentionDays:      7,
	MaxTotalGB:         300,
	MinFreeDiskGB:      50,
	MaxBodyMB:          5,
	MemoryBudgetMB:     512,
	RedactHeaders:      true,
}

// snapshot 保存一份经过范围修正的只读副本，热路径用 atomic 读取，避免与配置管理器的锁争用。
var snapshot atomic.Pointer[RequestRecordSetting]

func init() {
	config.GlobalConfig.Register("request_record_setting", &requestRecordSetting)
	UpdateAndSync()
}

func clamp(value, minimum, maximum int) int {
	if value < minimum {
		return minimum
	}
	if value > maximum {
		return maximum
	}
	return value
}

// UpdateAndSync 在配置从数据库加载或被修改后调用，生成经过范围修正的副本。
func UpdateAndSync() {
	current := requestRecordSetting
	current.RetentionDays = clamp(current.RetentionDays, MinRetentionDays, MaxRetentionDays)
	current.MaxTotalGB = clamp(current.MaxTotalGB, MinMaxTotalGB, MaxMaxTotalGB)
	current.MinFreeDiskGB = clamp(current.MinFreeDiskGB, 0, MaxMinFreeDiskGB)
	current.MaxBodyMB = clamp(current.MaxBodyMB, MinMaxBodyMB, MaxMaxBodyMB)
	current.MemoryBudgetMB = clamp(current.MemoryBudgetMB, MinMemoryBudget, MaxMemoryBudget)
	snapshot.Store(&current)
}

// Get 返回当前生效配置的副本，可在请求热路径上安全调用。
func Get() RequestRecordSetting {
	return *snapshot.Load()
}

// Set 用给定配置整体替换当前配置并刷新生效副本。
// 仅供测试与程序化修改使用；线上配置走数据库选项与 UpdateAndSync。
func Set(value RequestRecordSetting) {
	requestRecordSetting = value
	UpdateAndSync()
}
