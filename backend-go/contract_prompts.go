package main

import (
	_ "embed"
	"strings"
	"unicode/utf8"
)

//go:embed roles/contracts/general.md
var generalContractConstraints string

//go:embed roles/contracts/maintenance.md
var maintenanceContractConstraints string

//go:embed roles/contracts/delivery.md
var deliveryContractConstraints string

//go:embed roles/contracts/protocol.md
var contractOutputProtocol string

// This is the exact system message used before per-draft snapshots were introduced.
//
//go:embed roles/contracts/legacy-v1.md
var legacyContractSystemPrompt string

func contractPromptTemplates() []M {
	return []M{
		{"id": "delivery", "name": "精简履约验收（送签前）", "content": strings.TrimSpace(deliveryContractConstraints), "default": true},
		{"id": "general", "name": "通用交付验收", "content": strings.TrimSpace(generalContractConstraints)},
		{"id": "maintenance", "name": "软件维保送签前初审", "content": strings.TrimSpace(maintenanceContractConstraints)},
		{"id": "custom", "name": "自定义", "content": ""},
	}
}

func checkContractContent(content string) {
	if strings.TrimSpace(content) == "" || strings.ContainsRune(content, 0) || utf8.RuneCountInString(content) > 8000 {
		invalid("合同提取提示词须为 1 至 8000 字的正文")
	}
}

func newContractPrompt(options M, templates []M) M {
	templateID := str(templates[0], "id")
	var choice M
	if raw, supplied := options["extraction_prompt"]; supplied {
		choice = object(raw)
		templateID = str(choice, "template_id")
	}
	for _, template := range templates {
		if str(template, "id") != templateID {
			continue
		}
		if _, supplied := choice["revision"]; supplied && str(choice, "revision") != str(template, "revision") {
			conflict("提取模板已更新，请刷新模板后再生成")
		}
		content := str(template, "content")
		if _, edited := choice["content"]; edited {
			content = str(choice, "content")
		}
		checkContractContent(content)
		return M{"template_id": templateID, "template_name": template["name"], "content": content,
			"system_prompt": content + "\n\n" + strings.TrimSpace(contractOutputProtocol)}
	}
	invalid("提取模板不可用，请刷新模板后重新选择")
	return nil
}

func frozenContractPrompt(body M) M {
	if snapshot := object(body["extraction_prompt"]); snapshot != nil {
		return snapshot
	}
	prompt := strings.TrimSuffix(legacyContractSystemPrompt, "\n")
	return M{"template_id": "legacy-v1", "template_name": "旧版固定提示词", "legacy": true, "content": prompt, "system_prompt": prompt}
}
