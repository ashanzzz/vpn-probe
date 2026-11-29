// Package version carries build-time metadata injected via -ldflags.
package version

import "fmt"

var (
	// Version 语义化版本号，例如 v1.0.0；本地开发构建为 dev。
	Version = "dev"
	// Commit 构建对应的 git commit（短 SHA）。
	Commit = "none"
	// BuildTime 构建时间（RFC3339）。
	BuildTime = "unknown"
)

// Info 返回对外暴露的版本信息。
func Info() map[string]string {
	return map[string]string{
		"service":    "vpn-probe",
		"version":    Version,
		"commit":     Commit,
		"build_time": BuildTime,
	}
}

// String 人类可读的一行版本描述。
func String() string {
	return fmt.Sprintf("vpn-probe %s (commit %s, built %s)", Version, Commit, BuildTime)
}
