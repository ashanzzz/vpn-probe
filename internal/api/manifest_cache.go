package api

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"vpn-probe/internal/substore"
)

const manifestCacheTTL = 2 * time.Minute

var errSubStoreNotReady = errors.New("substore client not initialized")

// getManifestCached 返回 SubStore manifest 的缓存副本（stale-while-revalidate）。
//
// GetManifest 单次约 17s、响应 190KB+，直接同步调用会把整页订阅编排面板拖死。
// 策略：
//   - 缓存新鲜（<2min）：直接返回；
//   - 缓存过期：立刻返回旧数据，同时后台刷新一次；
//   - 无缓存：同步拉取（仅冷启动首屏）。
func (s *APIServer) getManifestCached(ctx context.Context) (*substore.SubStoreManifest, error) {
	if s.substoreClient == nil {
		return nil, errSubStoreNotReady
	}

	s.manifestMu.Lock()
	if s.manifestCache != nil {
		cached := s.manifestCache
		fresh := time.Since(s.manifestCacheAt) < manifestCacheTTL
		needRefresh := !fresh && !s.manifestRefreshing
		if needRefresh {
			s.manifestRefreshing = true
		}
		s.manifestMu.Unlock()

		if needRefresh {
			go s.refreshManifestAsync()
		}
		return cached, nil
	}
	s.manifestMu.Unlock()

	manifest, err := s.substoreClient.GetManifest(ctx)
	if err != nil {
		return nil, err
	}
	s.manifestMu.Lock()
	s.manifestCache = manifest
	s.manifestCacheAt = time.Now()
	s.manifestMu.Unlock()
	return manifest, nil
}

func (s *APIServer) refreshManifestAsync() {
	defer func() {
		s.manifestMu.Lock()
		s.manifestRefreshing = false
		s.manifestMu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	manifest, err := s.substoreClient.GetManifest(ctx)
	if err != nil || manifest == nil {
		return
	}
	s.manifestMu.Lock()
	s.manifestCache = manifest
	s.manifestCacheAt = time.Now()
	s.manifestMu.Unlock()
}

// manifestForResponse 返回可安全脱敏的副本：非管理员脱敏不能污染缓存本体。
func (s *APIServer) manifestForResponse(ctx context.Context, role Role) (*substore.SubStoreManifest, error) {
	manifest, err := s.getManifestCached(ctx)
	if err != nil {
		return nil, err
	}
	if role == RoleAdmin {
		return manifest, nil
	}

	raw, err := json.Marshal(manifest)
	if err != nil {
		return manifest, nil
	}
	var copyManifest substore.SubStoreManifest
	if err := json.Unmarshal(raw, &copyManifest); err != nil {
		return manifest, nil
	}
	substore.MaskManifestForNonAdmin(&copyManifest)
	return &copyManifest, nil
}
