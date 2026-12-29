package api

import (
	"fmt"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/278946647/sip-proxy/gfc-client/internal/render/unbound"
	"github.com/278946647/sip-proxy/gfc-client/internal/rules"
)

// ADR-0008: CN 规则数据（nft CN-IP / unbound CN-Domain）在线更新接口。
// 更新链路：抓取 → 校验 → 写覆盖层 $GFC_ETC/rules → 数据面联动。
// 联动失败由 rules 层自动回滚并重放，接口返回错误。

// applyRuleDataset 把覆盖层数据落到生效位置。
func (s *Server) applyRuleDataset(kind string) error {
	switch kind {
	case rules.KindCNIP:
		// reload-cn：TO_CN 原子重装；透明模式再重建 netdev 表回灌 no_steal_dst。
		// 透明模式下要重建 gfc_trans 表，耗时明显高于普通动作，给 120s。
		return s.runRoutingActionTimeout("reload-cn", 120*time.Second)
	case rules.KindCNDomain:
		// Render 会按"覆盖层优先"重新落盘 /etc/unbound/conf.d/cn.unbound.conf。
		if err := unbound.NewRenderer(s.cfg).Render(s.engine.LoadBundle()); err != nil {
			return err
		}
		if ok, msg := s.engine.ReloadDNS(); !ok {
			return fmt.Errorf("unbound reload 失败: %s", msg)
		}
		return nil
	}
	return fmt.Errorf("未知数据类型: %q", kind)
}

func (s *Server) listRuleDatasets(c *gin.Context) {
	s.ok(c, map[string]any{
		"datasets": s.rules.DatasetStatuses(),
		"dirs": map[string]string{
			"override": s.cfg.Paths.RulesOverrideDir,
			"bundled":  s.cfg.Paths.Root + "/share/rules",
			"backups":  s.cfg.Paths.BackupsDir + "/rules",
		},
	})
}

func (s *Server) updateRuleDataset(c *gin.Context) {
	kind := c.Param("kind")
	var body struct {
		Confirm bool `json:"confirm"`
	}
	_ = c.ShouldBindJSON(&body)
	res, err := s.rules.UpdateDataset(kind, body.Confirm)
	if err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	s.ok(c, res)
}

func (s *Server) rollbackRuleDataset(c *gin.Context) {
	res, err := s.rules.RollbackDataset(c.Param("kind"))
	if err != nil {
		s.fail(c, 400, err.Error())
		return
	}
	s.ok(c, res)
}

func (s *Server) listRuleDatasetBackups(c *gin.Context) {
	s.ok(c, map[string]any{"backups": s.rules.ListBackups(c.Param("kind"))})
}
