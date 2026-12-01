package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"vpn-probe/internal/model"
)

// initRecordTables 补齐离线率/记录功能所需的列与新表（幂等）。
func (s *Store) initRecordTables() error {
	alters := []string{
		"ALTER TABLE probe_history ADD COLUMN node_id TEXT",
		"ALTER TABLE probe_history ADD COLUMN node_type TEXT",
		"ALTER TABLE probe_history ADD COLUMN fault_type TEXT",
		"ALTER TABLE probe_history ADD COLUMN offline_reason TEXT",
		"ALTER TABLE probe_history ADD COLUMN probe_kind TEXT",
		"ALTER TABLE probe_history ADD COLUMN run_id TEXT",
		"ALTER TABLE offline_rate_state ADD COLUMN published INTEGER DEFAULT 1",
	}
	for _, q := range alters {
		_, _ = s.db.Exec(q) // 列已存在时报错，忽略
	}
	// 历史行回填稳定键（以名称为准，与 Scheduler 的 nodeStates 键一致）
	_, _ = s.db.Exec("UPDATE probe_history SET node_id = name WHERE (node_id IS NULL OR node_id = '') AND name IS NOT NULL AND name != ''")

	schema := `
	CREATE INDEX IF NOT EXISTS idx_probe_node_tested ON probe_history(node_id, tested_at);
	CREATE INDEX IF NOT EXISTS idx_probe_name_tested ON probe_history(name, tested_at);

	CREATE TABLE IF NOT EXISTS chain_history (
		id TEXT PRIMARY KEY,
		chain_id TEXT NOT NULL,
		chain_name TEXT,
		original_url TEXT,
		transit_name TEXT,
		landing_name TEXT,
		online INTEGER,
		latency_ms INTEGER,
		china_exit INTEGER,
		failed_segment TEXT,
		segments_json TEXT,
		offline_reason TEXT,
		probe_kind TEXT,
		run_id TEXT,
		tested_at DATETIME
	);
	CREATE INDEX IF NOT EXISTS idx_chain_history_chain ON chain_history(chain_id, tested_at);

	CREATE TABLE IF NOT EXISTS group_change_log (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		changed_at DATETIME NOT NULL,
		node_id TEXT NOT NULL,
		name TEXT,
		is_self INTEGER,
		node_kind TEXT,
		from_state TEXT,
		to_state TEXT,
		from_group TEXT,
		to_group TEXT,
		reason TEXT,
		evidence_json TEXT,
		actor TEXT,
		chain_id TEXT,
		chain_segments_json TEXT,
		run_id TEXT
	);
	CREATE INDEX IF NOT EXISTS idx_group_change_time ON group_change_log(changed_at DESC, id DESC);
	CREATE INDEX IF NOT EXISTS idx_group_change_node ON group_change_log(node_id, changed_at DESC);

	CREATE TABLE IF NOT EXISTS node_events (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		node_id TEXT NOT NULL,
		name TEXT,
		event_type TEXT NOT NULL,
		started_at DATETIME NOT NULL,
		ended_at DATETIME,
		fault_type TEXT,
		detail_json TEXT,
		created_at DATETIME
	);
	CREATE INDEX IF NOT EXISTS idx_node_events_node ON node_events(node_id, started_at DESC);

	CREATE TABLE IF NOT EXISTS probe_history_hourly (
		node_id TEXT NOT NULL,
		name TEXT,
		hour_start DATETIME NOT NULL,
		sample_count INTEGER,
		online_count INTEGER,
		avg_ms REAL,
		p50_ms REAL,
		p95_ms REAL,
		max_ms INTEGER,
		PRIMARY KEY (node_id, hour_start)
	);

	CREATE TABLE IF NOT EXISTS offline_rate_state (
		node_id TEXT PRIMARY KEY,
		name TEXT,
		state TEXT NOT NULL,
		published INTEGER DEFAULT 1,
		state_since DATETIME,
		removed_at DATETIME,
		slots_in_state INTEGER DEFAULT 0,
		observe_rounds_done INTEGER DEFAULT 0,
		last_rate REAL DEFAULT 0,
		last_slots_total INTEGER DEFAULT 0,
		last_slots_offline INTEGER DEFAULT 0,
		updated_at DATETIME
	);
	`
	if _, err := s.db.Exec(schema); err != nil {
		return err
	}
	// 已有库（表已存在时 CREATE 不生效）补 published 列
	_, _ = s.db.Exec("ALTER TABLE offline_rate_state ADD COLUMN published INTEGER DEFAULT 1")
	return nil
}

// OfflineRateStateRow 离线率状态机持久化行。
type OfflineRateStateRow struct {
	NodeID            string
	Name              string
	State             model.GroupRuleState
	Published         bool
	StateSince        time.Time
	RemovedAt         *time.Time
	SlotsInState      int
	ObserveRoundsDone int
	LastRate          float64
	LastSlotsTotal    int
	LastSlotsOffline  int
	UpdatedAt         time.Time
}

func (s *Store) GetOfflineRateState(ctx context.Context, nodeID string) (*OfflineRateStateRow, error) {
	var r OfflineRateStateRow
	var state, stateSince, removedAt, updatedAt sql.NullString
	var publishedInt int
	err := s.db.QueryRowContext(ctx, `SELECT node_id, COALESCE(name,''), state, COALESCE(published,1), state_since, removed_at, slots_in_state, observe_rounds_done, last_rate, last_slots_total, last_slots_offline, updated_at FROM offline_rate_state WHERE node_id = ?`, nodeID).Scan(
		&r.NodeID, &r.Name, &state, &publishedInt, &stateSince, &removedAt, &r.SlotsInState, &r.ObserveRoundsDone, &r.LastRate, &r.LastSlotsTotal, &r.LastSlotsOffline, &updatedAt)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	r.State = model.GroupRuleState(state.String)
	r.Published = publishedInt == 1
	if stateSince.Valid {
		r.StateSince, _ = time.Parse(time.RFC3339, stateSince.String)
	}
	if removedAt.Valid && removedAt.String != "" {
		if t, e := time.Parse(time.RFC3339, removedAt.String); e == nil {
			r.RemovedAt = &t
		}
	}
	if updatedAt.Valid {
		r.UpdatedAt, _ = time.Parse(time.RFC3339, updatedAt.String)
	}
	return &r, nil
}

func (s *Store) SaveOfflineRateState(ctx context.Context, r *OfflineRateStateRow) error {
	if r == nil || r.NodeID == "" {
		return nil
	}
	removed := ""
	if r.RemovedAt != nil {
		removed = r.RemovedAt.Format(time.RFC3339)
	}
	publishedInt := 0
	if r.Published {
		publishedInt = 1
	}
	_, err := s.db.ExecContext(ctx, `
	INSERT INTO offline_rate_state (node_id, name, state, published, state_since, removed_at, slots_in_state, observe_rounds_done, last_rate, last_slots_total, last_slots_offline, updated_at)
	VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(node_id) DO UPDATE SET
		name=excluded.name, state=excluded.state, published=excluded.published, state_since=excluded.state_since, removed_at=excluded.removed_at,
		slots_in_state=excluded.slots_in_state, observe_rounds_done=excluded.observe_rounds_done,
		last_rate=excluded.last_rate, last_slots_total=excluded.last_slots_total, last_slots_offline=excluded.last_slots_offline,
		updated_at=excluded.updated_at`,
		r.NodeID, r.Name, string(r.State), publishedInt, r.StateSince.Format(time.RFC3339), removed, r.SlotsInState, r.ObserveRoundsDone,
		r.LastRate, r.LastSlotsTotal, r.LastSlotsOffline, time.Now().Format(time.RFC3339))
	return err
}

func (s *Store) ListOfflineRateStates(ctx context.Context) ([]*OfflineRateStateRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT node_id, COALESCE(name,''), state, COALESCE(published,1), state_since, removed_at, slots_in_state, observe_rounds_done, last_rate, last_slots_total, last_slots_offline, updated_at FROM offline_rate_state`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*OfflineRateStateRow
	for rows.Next() {
		var r OfflineRateStateRow
		var state, stateSince, removedAt, updatedAt sql.NullString
		var publishedInt int
		if err := rows.Scan(&r.NodeID, &r.Name, &state, &publishedInt, &stateSince, &removedAt, &r.SlotsInState, &r.ObserveRoundsDone, &r.LastRate, &r.LastSlotsTotal, &r.LastSlotsOffline, &updatedAt); err != nil {
			return nil, err
		}
		r.State = model.GroupRuleState(state.String)
		r.Published = publishedInt == 1
		if stateSince.Valid {
			r.StateSince, _ = time.Parse(time.RFC3339, stateSince.String)
		}
		if removedAt.Valid && removedAt.String != "" {
			if t, e := time.Parse(time.RFC3339, removedAt.String); e == nil {
				r.RemovedAt = &t
			}
		}
		if updatedAt.Valid {
			r.UpdatedAt, _ = time.Parse(time.RFC3339, updatedAt.String)
		}
		out = append(out, &r)
	}
	return out, nil
}

// scanProbeRows 统一扫描 probe_history 行（含新列）。
func scanProbeRows(rows *sql.Rows) ([]*model.NodeProbeResult, error) {
	list := make([]*model.NodeProbeResult, 0)
	for rows.Next() {
		var r model.NodeProbeResult
		var isSelfInt, onlineInt, chinaExitInt int
		var catStr, statusText, diagJSON, splitJSON, testedAtStr string
		var nodeID, nodeType, faultType, offlineReason, probeKind, runID sql.NullString
		err := rows.Scan(
			&r.ID, &r.OriginalURL, &r.Name, &r.Protocol,
			&isSelfInt, &onlineInt, &r.LatencyMs, &chinaExitInt,
			&r.ExitIP, &r.ExitCountry, &r.ExitCity, &r.ExitISP, &r.ExitIPType,
			&catStr, &statusText, &r.ErrorMsg, &diagJSON, &splitJSON, &testedAtStr,
			&nodeID, &nodeType, &faultType, &offlineReason, &probeKind, &runID,
		)
		if err != nil {
			return nil, err
		}
		r.IsSelf = isSelfInt == 1
		r.Online = onlineInt == 1
		r.ChinaExit = chinaExitInt == 1
		r.Category = model.Category(catStr)
		r.StatusText = statusText
		r.TestedAt, _ = time.Parse(time.RFC3339, testedAtStr)
		r.NodeID = nodeID.String
		r.NodeType = nodeType.String
		r.OfflineReason = offlineReason.String
		r.ProbeKind = probeKind.String
		r.RunID = runID.String
		if diagJSON != "" {
			var diag model.DiagnosticInfo
			if json.Unmarshal([]byte(diagJSON), &diag) == nil {
				r.Diagnostic = &diag
			}
		}
		if r.Diagnostic == nil && faultType.String != "" {
			r.Diagnostic = &model.DiagnosticInfo{FaultType: model.FaultType(faultType.String)}
		}
		if splitJSON != "" {
			var sp model.SplitInfo
			if json.Unmarshal([]byte(splitJSON), &sp) == nil {
				r.Split = &sp
			}
		}
		if r.NodeID == "" {
			r.NodeID = model.StableNodeID(&r)
		}
		list = append(list, &r)
	}
	return list, nil
}

const probeHistoryCols = `id, original_url, name, protocol, is_self, online, latency_ms,
	china_exit, exit_ip, exit_country, COALESCE(exit_city, ''), COALESCE(exit_isp, ''), COALESCE(exit_ip_type, ''),
	category, COALESCE(status_text, ''), error_msg,
	COALESCE(diagnostic_json, ''), COALESCE(split_json, ''), tested_at,
	COALESCE(node_id,''), COALESCE(node_type,''), COALESCE(fault_type,''), COALESCE(offline_reason,''), COALESCE(probe_kind,''), COALESCE(run_id,'')`

// GetNodeSamples 按节点 + 时间窗查询探测样本（升序）。
// node_id 精确匹配无结果时回退按 name 匹配（兼容历史行 node_id 未回填、
// 前端以名称查询的场景，见验收 H1）。
func (s *Store) GetNodeSamples(ctx context.Context, nodeID string, from, to time.Time, probeKinds []string) ([]*model.NodeProbeResult, error) {
	out, err := s.getNodeSamplesBy(ctx, "node_id", nodeID, from, to, probeKinds)
	if err != nil || len(out) > 0 {
		return out, err
	}
	return s.getNodeSamplesBy(ctx, "name", nodeID, from, to, probeKinds)
}

func (s *Store) getNodeSamplesBy(ctx context.Context, col, val string, from, to time.Time, probeKinds []string) ([]*model.NodeProbeResult, error) {
	q := `SELECT ` + probeHistoryCols + ` FROM probe_history WHERE ` + col + ` = ? AND tested_at >= ? AND tested_at <= ?`
	args := []any{val, from.Format(time.RFC3339), to.Format(time.RFC3339)}
	if len(probeKinds) > 0 {
		ph := make([]string, len(probeKinds))
		for i, k := range probeKinds {
			ph[i] = "?"
			args = append(args, k)
		}
		q += ` AND probe_kind IN (` + strings.Join(ph, ",") + `)`
	}
	q += ` ORDER BY tested_at ASC`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanProbeRows(rows)
}

// GetSamplesInWindow 查询窗口内全部节点样本（升序），供离线率批量计算。
func (s *Store) GetSamplesInWindow(ctx context.Context, from, to time.Time, probeKinds []string) ([]*model.NodeProbeResult, error) {
	q := `SELECT ` + probeHistoryCols + ` FROM probe_history WHERE tested_at >= ? AND tested_at <= ?`
	args := []any{from.Format(time.RFC3339), to.Format(time.RFC3339)}
	if len(probeKinds) > 0 {
		ph := make([]string, len(probeKinds))
		for i, k := range probeKinds {
			ph[i] = "?"
			args = append(args, k)
		}
		q += ` AND probe_kind IN (` + strings.Join(ph, ",") + `)`
	}
	q += ` ORDER BY tested_at ASC`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanProbeRows(rows)
}

// GetProbeRecords 单节点原始探测记录（降序，游标分页）。
// node_id 精确匹配无结果时回退按 name 匹配（与 GetNodeSamples 一致）。
func (s *Store) GetProbeRecords(ctx context.Context, nodeID string, limit int, before time.Time) ([]*model.NodeProbeResult, error) {
	out, err := s.getProbeRecordsBy(ctx, "node_id", nodeID, limit, before)
	if err != nil || len(out) > 0 {
		return out, err
	}
	return s.getProbeRecordsBy(ctx, "name", nodeID, limit, before)
}

func (s *Store) getProbeRecordsBy(ctx context.Context, col, val string, limit int, before time.Time) ([]*model.NodeProbeResult, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	q := `SELECT ` + probeHistoryCols + ` FROM probe_history WHERE ` + col + ` = ?`
	args := []any{val}
	if !before.IsZero() {
		q += ` AND tested_at < ?`
		args = append(args, before.Format(time.RFC3339))
	}
	q += ` ORDER BY tested_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanProbeRows(rows)
}

// SaveChainResult 保存一条链式探测结果到 chain_history。
func (s *Store) SaveChainResult(ctx context.Context, res *model.NodeProbeResult, transitName, landingName string) error {
	if res == nil {
		return nil
	}
	chainID := model.StableNodeID(res)
	segJSON := ""
	if len(res.Segments) > 0 {
		b, _ := json.Marshal(res.Segments)
		segJSON = string(b)
	}
	onlineInt, chinaInt := 0, 0
	if res.Online {
		onlineInt = 1
	}
	if res.ChinaExit {
		chinaInt = 1
	}
	kind := res.ProbeKind
	if kind == "" {
		kind = model.ProbeKindChain
	}
	_, err := s.db.ExecContext(ctx, `
	INSERT INTO chain_history (id, chain_id, chain_name, original_url, transit_name, landing_name, online, latency_ms, china_exit, failed_segment, segments_json, offline_reason, probe_kind, run_id, tested_at)
	VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		res.ID, chainID, res.Name, res.OriginalURL, transitName, landingName,
		onlineInt, res.LatencyMs, chinaInt, res.FailedSegment, segJSON, res.OfflineReason, kind, res.RunID, res.TestedAt.Format(time.RFC3339))
	return err
}

// ChainHistoryItem 链历史行（供整链离线率计算与家宽链状态展示）。
type ChainHistoryItem struct {
	ChainID       string
	ChainName     string
	TransitName   string
	LandingName   string
	Online        bool
	LatencyMs     int
	ChinaExit     bool
	FailedSegment string
	OfflineReason string
	Segments      []model.ChainSegmentResult
	TestedAt      time.Time
}

const chainHistoryCols = `chain_id, COALESCE(chain_name,''), COALESCE(transit_name,''), COALESCE(landing_name,''), online, latency_ms, china_exit, COALESCE(failed_segment,''), COALESCE(offline_reason,''), COALESCE(segments_json,''), tested_at`

func scanChainRows(rows *sql.Rows) ([]*ChainHistoryItem, error) {
	var out []*ChainHistoryItem
	for rows.Next() {
		var it ChainHistoryItem
		var onlineInt, chinaInt int
		var segJSON, tested string
		if err := rows.Scan(&it.ChainID, &it.ChainName, &it.TransitName, &it.LandingName, &onlineInt, &it.LatencyMs, &chinaInt, &it.FailedSegment, &it.OfflineReason, &segJSON, &tested); err != nil {
			return nil, err
		}
		it.Online = onlineInt == 1
		it.ChinaExit = chinaInt == 1
		if segJSON != "" {
			_ = json.Unmarshal([]byte(segJSON), &it.Segments)
		}
		it.TestedAt, _ = time.Parse(time.RFC3339, tested)
		out = append(out, &it)
	}
	return out, nil
}

func (s *Store) GetChainSamples(ctx context.Context, from, to time.Time) ([]*ChainHistoryItem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+chainHistoryCols+` FROM chain_history WHERE tested_at >= ? AND tested_at <= ? ORDER BY tested_at ASC`, from.Format(time.RFC3339), to.Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanChainRows(rows)
}

// GetLatestChainForLanding 返回某家宽（落地端）最近一条链探测结果，无记录时返回 nil。
func (s *Store) GetLatestChainForLanding(ctx context.Context, landingName string) (*ChainHistoryItem, error) {
	if landingName == "" {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+chainHistoryCols+` FROM chain_history WHERE landing_name = ? ORDER BY tested_at DESC LIMIT 1`, landingName)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items, err := scanChainRows(rows)
	if err != nil || len(items) == 0 {
		return nil, err
	}
	return items[0], nil
}

// SaveGroupChange 写一条分组变更流水。
func (s *Store) SaveGroupChange(ctx context.Context, e *model.GroupChangeLogEntry) error {
	if e == nil {
		return nil
	}
	evJSON := ""
	if e.Evidence != nil {
		b, _ := json.Marshal(e.Evidence)
		evJSON = string(b)
	}
	segJSON := ""
	if len(e.ChainSegments) > 0 {
		b, _ := json.Marshal(e.ChainSegments)
		segJSON = string(b)
	}
	isSelf := 0
	if e.IsSelf {
		isSelf = 1
	}
	ts := e.ChangedAt
	if ts.IsZero() {
		ts = time.Now()
	}
	_, err := s.db.ExecContext(ctx, `
	INSERT INTO group_change_log (changed_at, node_id, name, is_self, node_kind, from_state, to_state, from_group, to_group, reason, evidence_json, actor, chain_id, chain_segments_json, run_id)
	VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ts.Format(time.RFC3339), e.NodeID, e.Name, isSelf, e.NodeKind, e.FromState, e.ToState, e.FromGroup, e.ToGroup, e.Reason, evJSON, e.Actor, e.ChainID, segJSON, e.RunID)
	return err
}

// GroupChangeFilter 分组变更查询过滤。
type GroupChangeFilter struct {
	NodeID string
	Reason string
	From   time.Time
	To     time.Time
	Limit  int
	// Cursor 为 "changed_at|id" 复合游标（降序分页）
	Cursor string
}

func (s *Store) GetGroupChanges(ctx context.Context, f GroupChangeFilter) ([]*model.GroupChangeLogEntry, string, error) {
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	q := `SELECT id, changed_at, node_id, COALESCE(name,''), is_self, COALESCE(node_kind,''), COALESCE(from_state,''), COALESCE(to_state,''), COALESCE(from_group,''), COALESCE(to_group,''), COALESCE(reason,''), COALESCE(evidence_json,''), COALESCE(actor,''), COALESCE(chain_id,''), COALESCE(chain_segments_json,''), COALESCE(run_id,'') FROM group_change_log WHERE 1=1`
	var args []any
	if f.NodeID != "" {
		q += ` AND node_id = ?`
		args = append(args, f.NodeID)
	}
	if f.Reason != "" {
		q += ` AND reason = ?`
		args = append(args, f.Reason)
	}
	if !f.From.IsZero() {
		q += ` AND changed_at >= ?`
		args = append(args, f.From.Format(time.RFC3339))
	}
	if !f.To.IsZero() {
		q += ` AND changed_at <= ?`
		args = append(args, f.To.Format(time.RFC3339))
	}
	if f.Cursor != "" {
		parts := strings.SplitN(f.Cursor, "|", 2)
		if len(parts) == 2 {
			q += ` AND (changed_at < ? OR (changed_at = ? AND id < ?))`
			args = append(args, parts[0], parts[0], parts[1])
		}
	}
	q += ` ORDER BY changed_at DESC, id DESC LIMIT ?`
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	var out []*model.GroupChangeLogEntry
	for rows.Next() {
		var e model.GroupChangeLogEntry
		var changed string
		var isSelf int
		var evJSON, segJSON string
		if err := rows.Scan(&e.ID, &changed, &e.NodeID, &e.Name, &isSelf, &e.NodeKind, &e.FromState, &e.ToState, &e.FromGroup, &e.ToGroup, &e.Reason, &evJSON, &e.Actor, &e.ChainID, &segJSON, &e.RunID); err != nil {
			return nil, "", err
		}
		e.ChangedAt, _ = time.Parse(time.RFC3339, changed)
		e.IsSelf = isSelf == 1
		if evJSON != "" {
			_ = json.Unmarshal([]byte(evJSON), &e.Evidence)
		}
		if segJSON != "" {
			_ = json.Unmarshal([]byte(segJSON), &e.ChainSegments)
		}
		out = append(out, &e)
	}
	nextCursor := ""
	if len(out) > limit {
		last := out[limit-1]
		nextCursor = fmt.Sprintf("%s|%d", last.ChangedAt.Format(time.RFC3339), last.ID)
		out = out[:limit]
	}
	return out, nextCursor, nil
}

// SaveNodeEvent 写一条节点事件。
func (s *Store) SaveNodeEvent(ctx context.Context, e *model.NodeEvent) error {
	if e == nil {
		return nil
	}
	detail := ""
	if e.Detail != nil {
		b, _ := json.Marshal(e.Detail)
		detail = string(b)
	}
	ended := ""
	if e.EndedAt != nil {
		ended = e.EndedAt.Format(time.RFC3339)
	}
	created := e.CreatedAt
	if created.IsZero() {
		created = time.Now()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO node_events (node_id, name, event_type, started_at, ended_at, fault_type, detail_json, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		e.NodeID, e.Name, e.EventType, e.StartedAt.Format(time.RFC3339), ended, e.FaultType, detail, created.Format(time.RFC3339))
	return err
}

// CloseOfflineEvent 回填该节点最近一条未闭合 offline_start 事件的 ended_at（恢复配对）。
// 返回是否命中一行。
func (s *Store) CloseOfflineEvent(ctx context.Context, nodeID string, endedAt time.Time) (bool, error) {
	res, err := s.db.ExecContext(ctx, `
		UPDATE node_events SET ended_at = ?
		WHERE id = (SELECT id FROM node_events
			WHERE node_id = ? AND event_type = 'offline_start' AND (ended_at IS NULL OR ended_at = '')
			ORDER BY started_at DESC LIMIT 1)`,
		endedAt.Format(time.RFC3339), nodeID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) GetNodeEvents(ctx context.Context, nodeID string, limit int) ([]*model.NodeEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, node_id, COALESCE(name,''), event_type, started_at, COALESCE(ended_at,''), COALESCE(fault_type,''), COALESCE(detail_json,''), COALESCE(created_at,'') FROM node_events WHERE node_id = ? ORDER BY started_at DESC LIMIT ?`, nodeID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*model.NodeEvent
	for rows.Next() {
		var e model.NodeEvent
		var started, ended, created, detail string
		if err := rows.Scan(&e.ID, &e.NodeID, &e.Name, &e.EventType, &started, &ended, &e.FaultType, &detail, &created); err != nil {
			return nil, err
		}
		e.StartedAt, _ = time.Parse(time.RFC3339, started)
		if ended != "" {
			if t, err := time.Parse(time.RFC3339, ended); err == nil {
				e.EndedAt = &t
			}
		}
		e.CreatedAt, _ = time.Parse(time.RFC3339, created)
		if detail != "" {
			_ = json.Unmarshal([]byte(detail), &e.Detail)
		}
		out = append(out, &e)
	}
	return out, nil
}

// RetentionConfig 保留期清理参数。
type RetentionConfig struct {
	History   time.Duration
	Speed     time.Duration
	ChangeLog time.Duration
	Aggregate time.Duration
}

// CleanupRetention 删除过期数据并刷新小时聚合。返回各表删除行数。
func (s *Store) CleanupRetention(ctx context.Context, now time.Time, rc RetentionConfig) (map[string]int64, error) {
	out := map[string]int64{}
	// 先聚合再删原始，避免长周期曲线断档（聚合范围覆盖将被删除的全部历史）
	if err := s.AggregateHourly(ctx, time.Unix(0, 0), now); err != nil {
		return out, fmt.Errorf("aggregate hourly: %w", err)
	}
	del := func(table, col string, d time.Duration) error {
		if d <= 0 {
			return nil
		}
		res, err := s.db.ExecContext(ctx, fmt.Sprintf(`DELETE FROM %s WHERE %s < ?`, table, col), now.Add(-d).Format(time.RFC3339))
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		out[table] = n
		return nil
	}
	if err := del("probe_history", "tested_at", rc.History); err != nil {
		return out, err
	}
	if err := del("chain_history", "tested_at", rc.History); err != nil {
		return out, err
	}
	if err := del("speed_history", "tested_at", rc.Speed); err != nil {
		return out, err
	}
	if err := del("group_change_log", "changed_at", rc.ChangeLog); err != nil {
		return out, err
	}
	if err := del("node_events", "started_at", rc.ChangeLog); err != nil {
		return out, err
	}
	if err := del("probe_history_hourly", "hour_start", rc.Aggregate); err != nil {
		return out, err
	}
	return out, nil
}

// AggregateHourly 把 [from,to] 的原始探测聚合进 probe_history_hourly（幂等覆盖）。
func (s *Store) AggregateHourly(ctx context.Context, from, to time.Time) error {
	samples, err := s.GetSamplesInWindow(ctx, from, to, nil)
	if err != nil {
		return err
	}
	type bucket struct {
		nodeID, name string
		hour         time.Time
		lat          []int
		total        int
		online       int
		max          int
	}
	buckets := map[string]*bucket{}
	for _, r := range samples {
		hour := r.TestedAt.Truncate(time.Hour)
		key := r.NodeID + "|" + hour.Format(time.RFC3339)
		b := buckets[key]
		if b == nil {
			b = &bucket{nodeID: r.NodeID, name: r.Name, hour: hour}
			buckets[key] = b
		}
		b.total++
		if r.Online {
			b.online++
			b.lat = append(b.lat, r.LatencyMs)
			if r.LatencyMs > b.max {
				b.max = r.LatencyMs
			}
		}
	}
	for _, b := range buckets {
		avg, p50, p95 := latencyStats(b.lat)
		_, err := s.db.ExecContext(ctx, `
		INSERT INTO probe_history_hourly (node_id, name, hour_start, sample_count, online_count, avg_ms, p50_ms, p95_ms, max_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(node_id, hour_start) DO UPDATE SET name=excluded.name, sample_count=excluded.sample_count, online_count=excluded.online_count, avg_ms=excluded.avg_ms, p50_ms=excluded.p50_ms, p95_ms=excluded.p95_ms, max_ms=excluded.max_ms`,
			b.nodeID, b.name, b.hour.Format(time.RFC3339), b.total, b.online, avg, p50, p95, b.max)
		if err != nil {
			return err
		}
	}
	return nil
}

// HourlyPoint 小时聚合点。
type HourlyPoint struct {
	NodeID      string
	Name        string
	HourStart   time.Time
	SampleCount int
	OnlineCount int
	AvgMs       float64
	P50Ms       float64
	P95Ms       float64
	MaxMs       int
}

func (s *Store) GetHourlySeries(ctx context.Context, nodeID string, from, to time.Time) ([]*HourlyPoint, error) {
	q := `SELECT node_id, COALESCE(name,''), hour_start, sample_count, online_count, avg_ms, p50_ms, p95_ms, max_ms FROM probe_history_hourly WHERE hour_start >= ? AND hour_start <= ?`
	args := []any{from.Format(time.RFC3339), to.Format(time.RFC3339)}
	if nodeID != "" {
		q += ` AND node_id = ?`
		args = append(args, nodeID)
	}
	q += ` ORDER BY hour_start ASC`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*HourlyPoint
	for rows.Next() {
		var p HourlyPoint
		var hour string
		if err := rows.Scan(&p.NodeID, &p.Name, &hour, &p.SampleCount, &p.OnlineCount, &p.AvgMs, &p.P50Ms, &p.P95Ms, &p.MaxMs); err != nil {
			return nil, err
		}
		p.HourStart, _ = time.Parse(time.RFC3339, hour)
		out = append(out, &p)
	}
	return out, nil
}

func latencyStats(lat []int) (avg, p50, p95 float64) {
	if len(lat) == 0 {
		return 0, 0, 0
	}
	sorted := append([]int(nil), lat...)
	sort.Ints(sorted)
	sum := 0
	for _, v := range sorted {
		sum += v
	}
	avg = float64(sum) / float64(len(sorted))
	pct := func(p float64) float64 {
		idx := int(p * float64(len(sorted)))
		if idx >= len(sorted) {
			idx = len(sorted) - 1
		}
		return float64(sorted[idx])
	}
	return avg, pct(0.5), pct(0.95)
}
