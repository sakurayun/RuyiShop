package model

// 问卷模板库：管理员预制的一组常见题目，可在编辑商品问卷时一键导入。
// 全局共享库，由 mall:questionnaire:template 权限管理。参照 NotificationTemplate 范式。

// QuestionnaireTemplate 一份问卷模板（题目集合 + 说明）。
type QuestionnaireTemplate struct {
	Base
	Title       string `gorm:"size:120;not null" json:"title"`
	Description string `gorm:"size:500" json:"description"`
	// DescriptionRich 模板说明富文本（HTML）；为空则回退纯文本 Description。
	DescriptionRich string `gorm:"type:text" json:"description_rich"`
	Category        string `gorm:"size:32;not null;default:'general';index" json:"category"`
	IsEnabled       bool   `gorm:"not null;default:true" json:"is_enabled"`
	SortOrder       int    `gorm:"default:0" json:"sort_order"`
}

// QuestionnaireTemplateField 模板内一个题目，结构与 FormField 同构（去掉 SchemaID 绑定，
// 改绑 TemplateID）。导入商品问卷时按此结构复制为 FormField 并重生成唯一 Code。
type QuestionnaireTemplateField struct {
	Base
	TemplateID  uint   `gorm:"not null;index" json:"template_id"`
	Code        string `gorm:"size:60;not null" json:"code"`
	Label       string `gorm:"size:200;not null" json:"label"`
	Type        string `gorm:"size:20;not null" json:"type"`
	Placeholder string `gorm:"size:200" json:"placeholder"`
	HelpText    string `gorm:"size:400" json:"help_text"`
	HelpRich    string `gorm:"type:text" json:"help_rich"`
	IsRequired  bool   `gorm:"not null;default:false" json:"is_required"`
	Options     string `gorm:"type:jsonb;default:'[]'" json:"options"`
	Config      string `gorm:"type:jsonb;default:'{}'" json:"config"`
	MaxLen      int    `gorm:"default:0" json:"max_len"`
	AcceptMime  string `gorm:"size:200" json:"accept_mime"`
	MaxSizeKB   int    `gorm:"default:0" json:"max_size_kb"`
	SortOrder   int    `gorm:"default:0" json:"sort_order"`
}
