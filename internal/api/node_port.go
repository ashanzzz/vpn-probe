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
	"vpn-probe/internal/config"
	"vpn-probe/internal/logger"
	"vpn-probe/internal/monitor"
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

func extractYAMLNameValue(trimmedLine string) string {
	val := strings.TrimSpace(strings.TrimPrefix(trimmedLine, "- name:"))
	if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
		return val[1 : len(val)-1]
	}
	if idx := strings.Index(val, " #"); idx != -1 {
		val = strings.TrimSpace(val[:idx])
	}
	if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
		return val[1 : len(val)-1]
	}
	return val
}

func replacePortInURLLine(line string, oldPort, newPort int) (string, bool) {
	oldToken := ":" + strconv.Itoa(oldPort)
	newToken := ":" + strconv.Itoa(newPort)
	searchFrom := 0
	for {
		idx := strings.Index(line[searchFrom:], oldToken)
		if idx < 0 {
			return line, false
		}
		pos := searchFrom + idx
		after := pos + len(oldToken)
		if after == len(line) {
			return line[:pos] + newToken + line[after:], true
		}
		nextCh := line[after]
		switch nextCh {
		case '?', '#', '/', '"', '\'', ' ', '	', '\r':
			return line[:pos] + newToken + line[after:], true
		}
		searchFrom = after
	}
}

// replaceNodePortInConfig 在配置文本里把指定节点的 URL 端口换掉。
// 只动那个节点块里的 url 行（以及同行缩进内的 public_port），保留注释、缩进和其它字段（不能用 yaml.Marshal 重写，
// 那会把整份文件的人工注释全部抹掉）。
func replaceNodePortInConfig(text, nodeName string, oldPort, newPort int) (string, error) {
	lines := strings.Split(text, "\n")
	inBlock := false
	replaced := 0
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "- name:") {
			inBlock = extractYAMLNameValue(trimmed) == nodeName
			continue
		}
		if !inBlock {
			continue
		}
		if strings.HasPrefix(trimmed, "url:") {
			updated, ok := replacePortInURLLine(line, oldPort, newPort)
			if !ok {
				return "", fmt.Errorf("节点 %q 的 url 里没找到端口 :%d", nodeName, oldPort)
			}
			lines[i] = updated
			replaced++
			continue
		}
		if strings.HasPrefix(trimmed, "public_port:") {
			oldVal := strconv.Itoa(oldPort)
			newVal := strconv.Itoa(newPort)
			if strings.TrimSpace(strings.TrimPrefix(trimmed, "public_port:")) == oldVal {
				lines[i] = strings.Replace(line, oldVal, newVal, 1)
			}
			continue
		}
		if strings.HasPrefix(trimmed, "-") || (trimmed != "" && !strings.HasPrefix(trimmed, "#") && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "	")) {
			inBlock = false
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

	// 串行化端口改写事务，防止并发请求交叉写盘与回滚互相覆盖
	s.nodePortMu.Lock()
	defer s.nodePortMu.Unlock()

	s.configMu.Lock()
	cfgPath := s.configPath
	if s.cfg == nil || cfgPath == "" {
		s.configMu.Unlock()
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "config unavailable"})
	}

	var matched []config.MonitoredNode
	for _, n := range s.cfg.Monitor.Nodes {
		if req.Name != "" && n.Name == req.Name {
			matched = append(matched, n)
			break
		}
		if req.Name == "" && req.VPSID != "" && n.VPSID == req.VPSID {
			matched = append(matched, n)
		}
	}
	s.configMu.Unlock()

	if len(matched) == 0 {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "node not found"})
	}
	if len(matched) > 1 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"error":  "ambiguous_node",
			"detail": fmt.Sprintf("vps_id=%s 匹配到 %d 个多 NAT 实例，请指定 name", req.VPSID, len(matched)),
		})
	}
	node := matched[0]

	oldPort := nodePortFromURL(node.URL)
	if oldPort == 0 {
		return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{"error": "node url has no port"})
	}
	if oldPort == req.NewPublicPort {
		return c.JSON(fiber.Map{"status": "unchanged", "name": node.Name, "port": oldPort})
	}

	// 在线即端口可用，拒绝改写
	if s.scheduler != nil {
		var matchedState *monitor.NodeState
		for _, st := range s.scheduler.GetStatus() {
			if st == nil || st.LastResult == nil {
				continue
			}
			if !st.Config.IsSelf && !st.LastResult.IsSelf {
				continue
			}
			if (node.VPSID != "" && st.Config.VPSID == node.VPSID && (node.PrivatePort == 0 || st.Config.PrivatePort == 0 || st.Config.PrivatePort == node.PrivatePort)) ||
				(node.URL != "" && st.Config.URL == node.URL) ||
				(node.Name != "" && st.Config.Name == node.Name && st.Config.VPSID == node.VPSID) {
				matchedState = st
				break
			}
		}
		if matchedState != nil && matchedState.LastResult != nil && matchedState.LastResult.Online {
			logger.Audit("update_node_port", c.IP(), "/api/v1/nodes/port", "refused",
				fmt.Sprintf("%s online, refuse %d->%d", node.Name, oldPort, req.NewPublicPort))
			return c.Status(fiber.StatusConflict).JSON(fiber.Map{
				"error":  "node_online",
				"detail": "节点当前在线，端口已被真实握手证明可用，拒绝改写",
			})
		}
	}

	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "read config: " + err.Error()})
	}
	updated, err := replaceNodePortInConfig(string(raw), node.Name, oldPort, req.NewPublicPort)
	if err != nil {
		return c.Status(fiber.StatusUnprocessableEntity).JSON(fiber.Map{"error": err.Error()})
	}

	backup, err := config.WriteConfigSafely(cfgPath, []byte(updated), 0600, "api-port-"+node.Name)
	if err != nil {
		rolledBack := strings.Contains(err.Error(), "rolled back")
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "write config: " + err.Error(), "rolled_back": rolledBack})
	}

	// 热更新内存 + 调度器，让下一轮巡检直接使用新端口
	newURL := node.URL
	if replacedURL, ok := replacePortInURLLine(newURL, oldPort, req.NewPublicPort); ok {
		newURL = replacedURL
	}
	updateMemoryNode := func(matchURL, setURL string, setPort int) {
		s.configMu.Lock()
		defer s.configMu.Unlock()
		if s.cfg == nil {
			return
		}
		for i := range s.cfg.Monitor.Nodes {
			if s.cfg.Monitor.Nodes[i].Name == node.Name && s.cfg.Monitor.Nodes[i].URL == matchURL {
				s.cfg.Monitor.Nodes[i].URL = setURL
				s.cfg.Monitor.Nodes[i].PublicPort = setPort
				break
			}
		}
	}
	updateMemoryNode(node.URL, newURL, req.NewPublicPort)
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
		if err := config.WriteConfigInPlace(cfgPath, raw, 0600); err != nil {
			logger.Errorf("[NODE-PORT] 回滚写回失败: %v", err)
		}
		updateMemoryNode(newURL, node.URL, node.PublicPort)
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
