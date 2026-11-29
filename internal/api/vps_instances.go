package api

import (
	"github.com/gofiber/fiber/v2"
	"vpn-probe/internal/vpsmgr"
)

// handleListManagedInstances 返回手动添加 + 已导入的托管实例（永不回传密码）。
func (s *APIServer) handleListManagedInstances(c *fiber.Ctx) error {
	if s.vpsMgr == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "vps manager not initialized"})
	}
	insts := s.vpsMgr.ListManagedInstances()
	out := make([]*vpsmgr.VPSInstance, 0, len(insts))
	for _, i := range insts {
		clone := *i
		clone.SSHPassword = ""
		clone.SSHKey = ""
		out = append(out, &clone)
	}
	return c.JSON(fiber.Map{"status": "ok", "total": len(out), "instances": out})
}

// handleCreateManagedInstance 手动新增一台 VPS（IP + SSH 密码 + 端口）。
func (s *APIServer) handleCreateManagedInstance(c *fiber.Ctx) error {
	if s.vpsMgr == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "vps manager not initialized"})
	}
	var in vpsmgr.VPSInstance
	if err := c.BodyParser(&in); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	saved, err := s.vpsMgr.UpsertInstance(&in)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	clone := *saved
	clone.SSHPassword = ""
	clone.SSHKey = ""
	return c.JSON(fiber.Map{"status": "ok", "instance": &clone})
}

// handleUpdateManagedInstance 按 ID 更新名称、IP、端口、账号或密码。
func (s *APIServer) handleUpdateManagedInstance(c *fiber.Ctx) error {
	if s.vpsMgr == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "vps manager not initialized"})
	}
	var in vpsmgr.VPSInstance
	if err := c.BodyParser(&in); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	in.ID = c.Params("id")
	saved, err := s.vpsMgr.UpsertInstance(&in)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	clone := *saved
	clone.SSHPassword = ""
	clone.SSHKey = ""
	return c.JSON(fiber.Map{"status": "ok", "instance": &clone})
}

// handleDeleteManagedInstance 删除手动实例；hub 实例只做隐藏，不触碰控制面。
func (s *APIServer) handleDeleteManagedInstance(c *fiber.Ctx) error {
	if s.vpsMgr == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "vps manager not initialized"})
	}
	if err := s.vpsMgr.DeleteInstance(c.Params("id")); err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "ok"})
}

// handleHubCandidates 列出控制面实例，并标记哪些已经托管。
func (s *APIServer) handleHubCandidates(c *fiber.Ctx) error {
	if s.vpsMgr == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "vps manager not initialized"})
	}
	list, err := s.vpsMgr.HubCandidates(c.Context())
	if err != nil {
		return c.Status(fiber.StatusBadGateway).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "ok", "total": len(list), "instances": list})
}

// handleHubImport 把选中的控制面实例纳入托管。
func (s *APIServer) handleHubImport(c *fiber.Ctx) error {
	if s.vpsMgr == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "vps manager not initialized"})
	}
	var req struct {
		IDs []string `json:"ids"`
	}
	if err := c.BodyParser(&req); err != nil || len(req.IDs) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "ids is required"})
	}
	created, err := s.vpsMgr.ImportFromHub(c.Context(), req.IDs)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"status": "ok", "imported": len(created)})
}

// handleHubStatus 返回控制面地址与最近一次同步状态（不含凭据）。
func (s *APIServer) handleHubStatus(c *fiber.Ctx) error {
	if s.vpsMgr == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "vps manager not initialized"})
	}
	url, lastSync, lastErr := s.vpsMgr.HubStatus()
	resp := fiber.Map{"status": "ok", "url": url, "configured": url != ""}
	if !lastSync.IsZero() {
		resp["last_sync"] = lastSync.Format("2006-01-02 15:04:05")
	}
	if lastErr != "" {
		resp["last_error"] = lastErr
	}
	return c.JSON(resp)
}

// handleVPSRepair 只修复二进制、绝不改配置（用于 musl 主机被装上 glibc 构建的情况）。
func (s *APIServer) handleVPSRepair(c *fiber.Ctx) error {
	if s.vpsMgr == nil {
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "vps manager not initialized"})
	}
	var req struct {
		VPSID   string `json:"vps_id"`
		Version string `json:"version"`
	}
	if err := c.BodyParser(&req); err != nil || req.VPSID == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "vps_id is required"})
	}
	out, err := s.vpsMgr.RepairSoftwareWithVersion(c.Context(), req.VPSID, req.Version)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": err.Error(), "output": out})
	}
	return c.JSON(fiber.Map{"status": "ok", "output": out})
}
