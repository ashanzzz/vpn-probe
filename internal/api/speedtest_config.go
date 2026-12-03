package api

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"

	"vpn-probe/internal/config"
	customlog "vpn-probe/internal/logger"
	"vpn-probe/internal/speedtest"
)

type persistedSpeedtestConfig struct {
	SelfHostedURL10M string `json:"self_hosted_url_10m"`
	SelfHostedURL30M string `json:"self_hosted_url_30m"`
}

func speedtestPersistPath() string {
	if p := os.Getenv("VPN_PROBE_SPEEDTEST_CONFIG"); strings.TrimSpace(p) != "" {
		return p
	}
	return filepath.Join("data", "speedtest_config.json")
}

func loadPersistedSpeedtestConfig() (string, string) {
	raw, err := os.ReadFile(speedtestPersistPath())
	if err != nil {
		return "", ""
	}
	var cfg persistedSpeedtestConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return "", ""
	}
	return strings.TrimSpace(cfg.SelfHostedURL10M), strings.TrimSpace(cfg.SelfHostedURL30M)
}

func savePersistedSpeedtestConfig(cfg *config.Config, configPath, url10m, url30m string) (bool, bool, error) {
	jsonPath := speedtestPersistPath()
	_ = os.MkdirAll(filepath.Dir(jsonPath), 0755)
	payload, err := json.MarshalIndent(persistedSpeedtestConfig{
		SelfHostedURL10M: strings.TrimSpace(url10m),
		SelfHostedURL30M: strings.TrimSpace(url30m),
	}, "", "  ")
	if err != nil {
		return false, false, err
	}
	if err := os.WriteFile(jsonPath, payload, 0600); err != nil {
		return false, false, fmt.Errorf("write %s: %w", jsonPath, err)
	}

	yamlSaved := false
	if cfg != nil {
		cfg.SpeedTest.SelfHostedURL10M = strings.TrimSpace(url10m)
		cfg.SpeedTest.SelfHostedURL30M = strings.TrimSpace(url30m)
		targetPath := configPath
		if targetPath == "" {
			targetPath = "config.yaml"
		}
		if _, statErr := os.Stat(targetPath); statErr == nil {
			if saveErr := config.SaveConfig(targetPath, cfg); saveErr == nil {
				yamlSaved = true
			} else {
				customlog.Warnf("[SPEEDTEST] config.yaml save skipped (%v), persisted in %s", saveErr, jsonPath)
			}
		}
	}
	return true, yamlSaved, nil
}

type persistedSubstoreConfig struct {
	URL                  string `json:"url"`
	Username             string `json:"username"`
	Password             string `json:"password"`
	Token                string `json:"token"`
	Enabled              bool   `json:"enabled"`
	YamlSynced           bool   `json:"yaml_synced,omitempty"`
	GroupSelfOnline      string `json:"group_self_online"`
	GroupSelfOffline     string `json:"group_self_offline"`
	GroupSelfOnlineChina string `json:"group_self_online_china"`
	GroupSelfOnlineClean string `json:"group_self_online_clean"`
	GroupExtOnlineClean  string `json:"group_ext_online_clean"`
	GroupExtOnlineChina  string `json:"group_ext_online_china"`
}

func substorePersistPath() string {
	if p := os.Getenv("VPN_PROBE_SUBSTORE_CONFIG"); strings.TrimSpace(p) != "" {
		return p
	}
	return filepath.Join("data", "substore_config.json")
}

func loadPersistedSubstoreConfig() *persistedSubstoreConfig {
	raw, err := os.ReadFile(substorePersistPath())
	if err != nil {
		return nil
	}
	var cfg persistedSubstoreConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil
	}
	cfg.URL = strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	return &cfg
}

// shouldApplyPersistedSubstore 决定在重载 config.yaml 时是否使用 substore_config.json 覆写。
// 仅当 config.yaml 缺失，或上次 UI 写入未能落盘 YAML 且磁盘上的 config.yaml 未被人工改新时才生效。
func shouldApplyPersistedSubstore(cfgPath string, persisted *persistedSubstoreConfig) bool {
	if persisted == nil {
		return false
	}
	targetPath := strings.TrimSpace(cfgPath)
	if targetPath == "" {
		targetPath = "config.yaml"
	}
	yamlStat, err := os.Stat(targetPath)
	if err != nil {
		return true
	}
	if persisted.YamlSynced {
		return false
	}
	jsonStat, err := os.Stat(substorePersistPath())
	if err != nil {
		return false
	}
	return !yamlStat.ModTime().After(jsonStat.ModTime())
}

func applyPersistedSubstoreConfig(base *config.SubStoreConfig, persisted *persistedSubstoreConfig) *config.SubStoreConfig {
	out := &config.SubStoreConfig{}
	if base != nil {
		*out = *base
	}
	if persisted == nil {
		return out
	}
	if persisted.URL != "" {
		out.URL = strings.TrimRight(strings.TrimSpace(persisted.URL), "/")
	}
	if persisted.Username != "" {
		out.Username = persisted.Username
	}
	if persisted.Password != "" {
		out.Password = persisted.Password
	}
	if persisted.Token != "" {
		out.Token = persisted.Token
	}
	out.Enabled = persisted.Enabled
	if persisted.GroupSelfOnline != "" {
		out.GroupSelfOnline = persisted.GroupSelfOnline
	}
	if persisted.GroupSelfOffline != "" {
		out.GroupSelfOffline = persisted.GroupSelfOffline
	}
	if persisted.GroupSelfOnlineChina != "" {
		out.GroupSelfOnlineChina = persisted.GroupSelfOnlineChina
	}
	if persisted.GroupSelfOnlineClean != "" {
		out.GroupSelfOnlineClean = persisted.GroupSelfOnlineClean
	}
	if persisted.GroupExtOnlineClean != "" {
		out.GroupExtOnlineClean = persisted.GroupExtOnlineClean
	}
	if persisted.GroupExtOnlineChina != "" {
		out.GroupExtOnlineChina = persisted.GroupExtOnlineChina
	}
	return out
}

func savePersistedSubstoreConfig(cfg *config.Config, configPath string, subCfg *config.SubStoreConfig) (bool, bool, string, error) {
	if subCfg == nil {
		return false, false, "", fmt.Errorf("substore config is nil")
	}
	jsonPath := substorePersistPath()
	_ = os.MkdirAll(filepath.Dir(jsonPath), 0755)
	persistStruct := persistedSubstoreConfig{
		URL:                  strings.TrimRight(strings.TrimSpace(subCfg.URL), "/"),
		Username:             subCfg.Username,
		Password:             subCfg.Password,
		Token:                subCfg.Token,
		Enabled:              subCfg.Enabled,
		YamlSynced:           false,
		GroupSelfOnline:      subCfg.GroupSelfOnline,
		GroupSelfOffline:     subCfg.GroupSelfOffline,
		GroupSelfOnlineChina: subCfg.GroupSelfOnlineChina,
		GroupSelfOnlineClean: subCfg.GroupSelfOnlineClean,
		GroupExtOnlineClean:  subCfg.GroupExtOnlineClean,
		GroupExtOnlineChina:  subCfg.GroupExtOnlineChina,
	}
	payload, err := json.MarshalIndent(persistStruct, "", "  ")
	if err != nil {
		return false, false, "", err
	}
	if err := os.WriteFile(jsonPath, payload, 0600); err != nil {
		return false, false, "", fmt.Errorf("write %s: %w", jsonPath, err)
	}

	yamlSaved := false
	var yamlWarning string
	targetPath := strings.TrimSpace(configPath)
	if targetPath == "" {
		targetPath = "config.yaml"
	}
	if cfg != nil {
		cfg.SubStore = *subCfg
		if _, statErr := os.Stat(targetPath); statErr == nil {
			if saveErr := config.SaveConfig(targetPath, cfg); saveErr == nil {
				yamlSaved = true
				persistStruct.YamlSynced = true
				if updatedPayload, mErr := json.MarshalIndent(persistStruct, "", "  "); mErr == nil {
					_ = os.WriteFile(jsonPath, updatedPayload, 0600)
				}
			} else {
				yamlWarning = saveErr.Error()
				customlog.Warnf("[SUBSTORE] config.yaml save skipped (%v), persisted in %s", saveErr, jsonPath)
			}
		} else {
			yamlWarning = statErr.Error()
		}
	}
	return true, yamlSaved, yamlWarning, nil
}

func (s *APIServer) handleSaveSpeedtestConfig(c *fiber.Ctx) error {
	var req struct {
		SelfHostedURL10M string `json:"self_hosted_url_10m"`
		SelfHostedURL30M string `json:"self_hosted_url_30m"`
		Verify           *bool  `json:"verify,omitempty"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"status":  "error",
			"error":   err.Error(),
			"message": err.Error(),
		})
	}

	u10 := strings.TrimSpace(req.SelfHostedURL10M)
	u30 := strings.TrimSpace(req.SelfHostedURL30M)

	if err := speedtest.ValidateSelfHostedURL(u10); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"status":  "error",
			"error":   err.Error(),
			"message": err.Error(),
		})
	}
	if err := speedtest.ValidateSelfHostedURL(u30); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"status":  "error",
			"error":   err.Error(),
			"message": err.Error(),
		})
	}

	shouldVerify := req.Verify == nil || *req.Verify
	if shouldVerify {
		for _, item := range []struct {
			slot string
			url  string
		}{
			{"10m", u10},
			{"30m", u30},
		} {
			if item.url == "" {
				continue
			}
			code, _, probeErr := speedtest.ProbeSelfHostedEndpoint(c.Context(), item.url)
			if probeErr != nil {
				return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
					"status":      "error",
					"slot":        item.slot,
					"probe_url":   item.url,
					"status_code": code,
					"error":       probeErr.Error(),
					"message":     fmt.Sprintf("%s 测速端点预检失败: %v", strings.ToUpper(item.slot), probeErr),
				})
			}
		}
	}

	speedtest.SetSelfHostedSpeedURLsExact(u10, u30)
	s.configMu.Lock()
	if s.cfg != nil {
		s.cfg.SpeedTest.SelfHostedURL10M = strings.TrimSpace(u10)
		s.cfg.SpeedTest.SelfHostedURL30M = strings.TrimSpace(u30)
	}
	cfgSnapshot := s.cfg.Clone()
	cfgPath := s.configPath
	s.configMu.Unlock()
	jsonSaved, yamlSaved, saveErr := savePersistedSpeedtestConfig(cfgSnapshot, cfgPath, u10, u30)
	if saveErr != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{
			"status":  "error",
			"error":   saveErr.Error(),
			"message": saveErr.Error(),
		})
	}

	customlog.Audit("update_speedtest_config", c.IP(), "/api/speedtest/config", "success",
		fmt.Sprintf("10m=%s 30m=%s json=%v yaml=%v", customlog.MaskURL(u10), customlog.MaskURL(u30), jsonSaved, yamlSaved))

	saved10, saved30 := speedtest.GetSelfHostedSpeedURLs()
	return c.JSON(fiber.Map{
		"status":              "success",
		"self_hosted_url_10m": saved10,
		"self_hosted_url_30m": saved30,
		"persisted_json":      jsonSaved,
		"persisted_yaml":      yamlSaved,
		"message":             "自建测速端点已通过预检并持久化保存",
	})
}

func (s *APIServer) handleTestSpeedtestConfig(c *fiber.Ctx) error {
	var req struct {
		SelfHostedURL10M string `json:"self_hosted_url_10m"`
		SelfHostedURL30M string `json:"self_hosted_url_30m"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error(), "message": err.Error()})
	}

	type probeItem struct {
		Slot         string `json:"slot"`
		URL          string `json:"url"`
		OK           bool   `json:"ok"`
		StatusCode   int    `json:"status_code,omitempty"`
		SampledBytes int64  `json:"sampled_bytes,omitempty"`
		Error        string `json:"error,omitempty"`
	}

	var results []probeItem
	allOK := true
	for _, entry := range []struct {
		slot string
		raw  string
	}{
		{"10m", strings.TrimSpace(req.SelfHostedURL10M)},
		{"30m", strings.TrimSpace(req.SelfHostedURL30M)},
	} {
		if entry.raw == "" {
			continue
		}
		code, n, err := speedtest.ProbeSelfHostedEndpoint(c.Context(), entry.raw)
		item := probeItem{
			Slot:         entry.slot,
			URL:          entry.raw,
			OK:           err == nil,
			StatusCode:   code,
			SampledBytes: n,
		}
		if err != nil {
			item.Error = err.Error()
			allOK = false
		}
		results = append(results, item)
	}

	if len(results) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"ok":      false,
			"message": "请至少填写一个自建测速 URL 再执行预检",
		})
	}
	return c.JSON(fiber.Map{
		"ok":      allOK,
		"results": results,
	})
}

func (s *APIServer) handleGetRecentLogs(c *fiber.Ctx) error {
	limit := 100
	if raw := strings.TrimSpace(c.Query("lines")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= 500 {
			limit = parsed
		}
	}

	source := strings.ToLower(strings.TrimSpace(c.Query("source", "runtime")))
	logPath := filepath.Join("data", "vpn-probe.log")
	if source == "audit" {
		logPath = filepath.Join("data", "audit.log")
	} else if s != nil {
		if cfg := s.getConfig(); cfg != nil && strings.TrimSpace(cfg.Logging.FilePath) != "" {
			logPath = cfg.Logging.FilePath
		}
	}

	raw, err := os.ReadFile(logPath)
	if err != nil {
		return c.JSON(fiber.Map{
			"status": "ok",
			"source": source,
			"path":   logPath,
			"total":  0,
			"lines":  []string{},
		})
	}
	allLines := strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n")
	filtered := make([]string, 0, len(allLines))
	for _, line := range allLines {
		if strings.TrimSpace(line) != "" {
			filtered = append(filtered, line)
		}
	}
	if len(filtered) > limit {
		filtered = filtered[len(filtered)-limit:]
	}
	return c.JSON(fiber.Map{
		"status": "ok",
		"source": source,
		"path":   logPath,
		"total":  len(filtered),
		"lines":  filtered,
	})
}
