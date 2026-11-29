package vpsmgr

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// InstanceStore 托管实例的落盘持久化。
//
// 安全边界：文件里包含 SSH 密码，因此强制 0600；写入走 tmp + rename，
// 保证进程被 kill 时不会留下半截 JSON 把实例列表读崩。
type InstanceStore struct {
	path string
	mu   sync.Mutex
}

type instanceFile struct {
	Version   int            `json:"version"`
	Instances []*VPSInstance `json:"instances"`
}

func NewInstanceStore(path string) *InstanceStore {
	return &InstanceStore{path: path}
}

func (s *InstanceStore) Load() ([]*VPSInstance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.path == "" {
		return nil, nil
	}
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var f instanceFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	return f.Instances, nil
}

func (s *InstanceStore) Save(insts []*VPSInstance) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(instanceFile{Version: 1, Instances: insts}, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// defaultStorePath 选择实例落盘位置：
//  1. 显式 VPS_STORE_PATH 优先；
//  2. 配置目录下存在 data/ 时写进 data/（容器里 /app/data 是挂载卷，重建不丢）；
//  3. 否则与 config.yaml 同目录。
func defaultStorePath(configPath string) string {
	if p := strings.TrimSpace(os.Getenv("VPS_STORE_PATH")); p != "" {
		return p
	}
	base := "."
	if configPath != "" {
		base = filepath.Dir(configPath)
	}
	dataDir := filepath.Join(base, "data")
	if fi, err := os.Stat(dataDir); err == nil && fi.IsDir() {
		return filepath.Join(dataDir, "vps_instances.json")
	}
	return filepath.Join(base, "vps_instances.json")
}
