package api

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"vpn-probe/internal/logger"
)

// 单一写入入口：config.yaml 的节点端口只允许通过这个接口改。
//
// 背景：同一份配置曾被三个东西写过（vpn-probe 的 SaveConfig、vpsmgr 的自愈、
// 宿主机上的端口对齐脚本），备份命名/原子性/审计各不相同，出问题要挖几小时。
// 现在统一到这里：校验 → 备份 → 原子写 → 热更新内存 → 真实探测验证 → 失败回滚。
//
// 铁律：节点当前在线就说明端口是通的，直接拒绝——绝不去"修"一个能用的端口。

type nodePortUpdateRequest struct {
	Name          string `json:"name"`
	VPSID         string `json:"vps_id,omitempty"`
	NewPublicPort int    `json:"new_public_port"`
	Reason        string `json:"reason,omitempty"`
}

// replaceNodePortInConfig 在配置文本里把指定节点的 URL 端口换掉。
// 只动那个节点块里的 url 行，保留注释、缩进和其它字段（不能用 yaml.Marshal 重写，
// 那会把整份文件的人工注释全部抹掉）。
func replaceNodePortInConfig(text, nodeName string, oldPort, newPort int) (string, error) {
	lines := strings.Split(text, "\n")
	inBlock := false
	replaced := 0
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "- name:") {
			inBlock = strings.Contains(line, `"`+nodeName+`"`) || strings.HasSuffix(trimmed, nodeName)
			continue
		}
		if !inBlock {
			continue
		}
		if strings.HasPrefix(trimmed, "url:") {
			old := strconv.Itoa(oldPort)
			next := strconv.Itoa(newPort)
			candidates := []struct{ from, to string }{
				{":" + old + "?", ":" + next + "?"},
				{":" + old + `"`, ":" + next + `"`},
			}
			updated := line
			for _, c := range candidates {
				if strings.Contains(updated, c.from) {
					updated = strings.Replace(updated, c.from, c.to, 1)
					break
				}
			}
			if updated == line {
				return "", fmt.Errorf("节点 %q 的 url 里没找到端口 :%d", nodeName, oldPort)
			}
			lines[i] = updated
			replaced++
			inBlock = false
			continue
		}
		// 进入下一个节点块前，块内只允许有一行 url
		if strings.HasPrefix(trimmed, "is_self:") || strings.HasPrefix(trimmed, "vps_id:") ||
			strings.HasPrefix(trimmed, "public_port:") || strings.HasPrefix(trimmed, "private_port:") {
			continue
		}
	}
	if replaced != 1 {
		return "", fmt.Errorf("节点 %q 的端口替换次数异常: %d", nodeName, replaced)
	}
	return strings.Join(lines, "\n"), nil
}

func nodePortFromURL(raw string) int {
	u, err := url.Parse(raw)
	if err != nil {
		return 0
	}
	p, _ := strconv.Atoi(u.Port())
	return p
}

// writeConfigInPlace 就地覆写 config.yaml。
//
// 不能用「临时文件 + rename」：生产环境里 config.yaml 是单文件 bind mount
// （/mnt/cache/appdata/.../config.yaml -> /app/config.yaml），对被挂载文件 rename
// 会直接 EBUSY。所以走 O_TRUNC 就地写；调用方必须事先留好备份，失败时就地回滚。
func writeConfigInPlace(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func sanitizeTag(s string) string {
	out := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			return r
		}
		return '-'
	}, s)
	if len(out) > 40 {
		out = out[:40]
	}
	return out
}

// handleUpdateNodePort POST /api/v1/nodes/port
func (s *APIServer) handleUpdateNodePort(c *fiber.Ctx) error {
	if role, _ := c.Locals("role").(Role); role != RoleAdmin {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "admin privilege required"})
	}
	var req nodePortUpdateRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid json"})
	}
	if req.NewPublicPort <= 0 || req.NewPublicPort > 65535 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "new_public_port out of range"})
	}
	if s.cfg == nil || s.configPath == "" {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "config unavailable"})
	}

	idx := -1
	for i, n := range s.cfg.Monitor.Nodes {
		if req.Name != "" && n.Name == req.Name {
			idx = i
			break
		}
		if req.Name == "" && req.VPSID != "" && n.VPSID == req.VPSID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "node not found"})
	}
	node := s.cfg.Monitor.Nodes[idx]
	oldPort := nodePortFromURL(node.URL)
	if oldPort == 0 {
		return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{"error": "node url has no port"})
	}
	if oldPort == req.NewPublicPort {
		return c.JSON(fiber.Map{"status": "unchanged", "name": node.Name, "port": oldPort})
	}

	// 在线即端口可用，拒绝改写
	if s.scheduler != nil {
		if st, ok := s.scheduler.GetStatus()[node.Name]; ok && st != nil && st.LastResult != nil && st.LastResult.Online {
			logger.Audit("update_node_port", c.IP(), "/api/v1/nodes/port", "refused",
				fmt.Sprintf("%s online, refuse %d->%d", node.Name, oldPort, req.NewPublicPort))
			return c.Status(fiber.StatusConflict).JSON(fiber.Map{
				"error":  "node_online",
				"detail": "节点当前在线，端口已被真实握手证明可用，拒绝改写",
			})
		}
	}

	raw, err := os.ReadFile(s.configPath)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "read config: " + err.Error()})
	}
	updated, err := replaceNodePortInConfig(string(raw), node.Name, oldPort, req.NewPublicPort)
	if err != nil {
		return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{"error": err.Error()})
	}

	// 备份必须落在持久化目录：config.yaml 在容器里是单文件挂载，旁边写备份会落在
	// 容器可写层，容器一重建就没了。默认 data/config-backups（即宿主 data 目录）。
	backupDir := os.Getenv("VPN_PROBE_CONFIG_BACKUP_DIR")
	if backupDir == "" {
		backupDir = filepath.Join("data", "config-backups")
	}
	if err := os.MkdirAll(backupDir, 0700); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "backup dir: " + err.Error()})
	}
	backup := filepath.Join(backupDir, fmt.Sprintf("config.yaml.bak.%s-api-port-%s",
		time.Now().Format("20060102_150405"), sanitizeTag(node.Name)))
	if err := os.WriteFile(backup, raw, 0600); err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "backup: " + err.Error()})
	}
	if err := writeConfigInPlace(s.configPath, []byte(updated)); err != nil {
		// 写坏就地回滚，不留半截文件
		_ = writeConfigInPlace(s.configPath, raw)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "write config: " + err.Error(), "rolled_back": true})
	}

	// 热更新内存 + 调度器，让下一轮巡检直接使用新端口
	newURL := node.URL
	if old := ":" + strconv.Itoa(oldPort); strings.Contains(newURL, old) {
		newURL = strings.Replace(newURL, old, ":"+strconv.Itoa(req.NewPublicPort), 1)
	}
	s.cfg.Monitor.Nodes[idx].URL = newURL
	s.cfg.Monitor.Nodes[idx].PublicPort = req.NewPublicPort
	if s.scheduler != nil {
		s.scheduler.UpdateNodeURL(node.URL, newURL)
	}

	// 闭环验证：真打一次，不通就回滚
	verified := false
	latency := 0
	detail := ""
	if s.engine != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		res := s.engine.ProbeOne(ctx, newURL, true, false, 40)
		if res != nil {
			verified = res.Online
			latency = res.LatencyMs
			if res.Diagnostic != nil {
				detail = res.Diagnostic.StatusText
			}
		}
	}
	if s.engine != nil && !verified {
		if err := writeConfigInPlace(s.configPath, raw); err != nil {
			logger.Errorf("[NODE-PORT] 回滚写回失败: %v", err)
		}
		s.cfg.Monitor.Nodes[idx].URL = node.URL
		s.cfg.Monitor.Nodes[idx].PublicPort = node.PublicPort
		if s.scheduler != nil {
			s.scheduler.UpdateNodeURL(newURL, node.URL)
		}
		logger.Audit("update_node_port", c.IP(), "/api/v1/nodes/port", "rollback",
			fmt.Sprintf("%s %d->%d unverified: %s", node.Name, oldPort, req.NewPublicPort, detail))
		return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{
			"error":       "verification_failed",
			"detail":      detail,
			"rolled_back": true,
		})
	}

	logger.Audit("update_node_port", c.IP(), "/api/v1/nodes/port", "success",
		fmt.Sprintf("%s %d->%d verified=%v latency=%dms reason=%s",
			node.Name, oldPort, req.NewPublicPort, verified, latency, req.Reason))
	return c.JSON(fiber.Map{
		"status":     "updated",
		"name":       node.Name,
		"old_port":   oldPort,
		"new_port":   req.NewPublicPort,
		"verified":   verified,
		"latency_ms": latency,
		"backup":     filepath.Base(backup),
	})
}
