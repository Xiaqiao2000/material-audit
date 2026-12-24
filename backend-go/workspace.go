package main

import (
	"errors"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// The storage owner also supplies the workspace transaction lock and the AAD
// for encrypted model keys. It has no credentials or login role.
const sharedWorkspaceID = "00000000000000000000000000000001"
const sharedWorkspaceUsername = "__audit_workspace__"

func ensureSharedWorkspace(d *gorm.DB) {
	var u User
	err := d.First(&u, "id=?", sharedWorkspaceID).Error
	if err == nil {
		if u.Username != sharedWorkspaceUsername || u.Role != "workspace" || u.Status != "disabled" {
			panic("共享工作区存储标识冲突")
		}
		return
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		must(err)
	}
	u = User{ID: sharedWorkspaceID, Username: sharedWorkspaceUsername, DisplayName: "团队工作区", Role: "workspace", Status: "disabled", AuthSource: "system"}
	check(d.Create(&u))
	seedRules(d, sharedWorkspaceID)
}

func (s *Server) workspaceID(c *gin.Context) string {
	if s.sharedWorkspace {
		return sharedWorkspaceID
	}
	return who(c).ID
}

// Store the name as it was when the action occurred, along with the stable
// local id and directory username. Never serialize the User model itself.
func actorSnapshot(u User) M {
	return M{"id": u.ID, "username": u.Username, "display_name": u.DisplayName}
}

var actionLabels = map[string]string{
	"create": "新建", "edit": "修改", "delete": "删除", "publish": "发布",
	"disable": "停用", "enable": "启用", "reset": "重置密码", "adopt": "采纳建议",
	"cancel": "取消", "trash": "移入回收站", "restore": "恢复", "purge": "永久删除",
	"transfer_rules": "转入合同条款至", "import_rules": "导入审核点至", "restore_default": "恢复默认",
}
var resourceLabels = map[string]string{
	"contract_template": "合同规则提示词模板",
	"folder":            "目录", "tag": "组件标签", "version": "规则版本", "point": "审核点",
	"model": "模型配置", "audit_role": "职责文件", "material": "资料", "audit": "审核",
	"record": "操作记录", "user": "用户",
	"dc_project": "维保项目", "dc_record": "巡检记录", "dc_item": "巡检项", "dc_attachment": "巡检凭证", "dc_document": "审核文档",
}

// This is written in the transaction that changes the resource. The log
// contains only identity and target metadata, never model keys or form bodies.
func (s *Server) logWorkspaceChange(d *gorm.DB, actor User, action, kind, id, name string) {
	if !s.sharedWorkspace {
		return
	}
	title := actionLabels[action] + resourceLabels[kind] + " · " + name
	check(d.Create(&Operation{ID: uid(), OwnerID: sharedWorkspaceID, Type: "change", Status: "completed",
		Title: truncateTitle(title), Body: pack(M{"actor": actorSnapshot(actor), "action": action,
			"target_type": kind, "target_id": id, "target_name": name, "finished_at": time.Now().UTC()})}))
}
