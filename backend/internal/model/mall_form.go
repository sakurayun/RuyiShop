package model

// 商品交付表单（FormSchema）+ 字段（FormField）+ 引用附件（FormAttachment）。
//
// 一个 SKU 或一个增项选项可挂一份 Schema；Schema 内可有任意数量字段。
// 用户下单时由 service/mall_order_form.go 把命中的 Schema 展开为 OrderFormEntry。

const (
	FormSubjectSku   = "sku"          // FormSchema.SubjectID = sku.id
	FormSubjectAddon = "addon_option" // FormSchema.SubjectID = product_addon_options.id
)

const (
	FormFieldText     = "text"
	FormFieldTextarea = "textarea"
	FormFieldRadio    = "radio"    // 单选
	FormFieldCheckbox = "checkbox" // 多选
	FormFieldFile     = "file"     // 单文件上传
	// —— 升级新增题型 ——
	FormFieldSelect    = "select"    // 下拉单选（复用 Options）
	FormFieldNumber    = "number"    // 数字（Config: min/max/step/precision）
	FormFieldDate      = "date"      // 日期
	FormFieldDatetime  = "datetime"  // 日期时间
	FormFieldMultifile = "multifile" // 多文件上传（Config: multiMax；mime 复用 AcceptMime）
	FormFieldEmail     = "email"     // 邮箱（格式校验）
	FormFieldPhone     = "phone"     // 手机号（格式校验）
	FormFieldURL       = "url"       // 链接（格式校验）
	FormFieldRating    = "rating"    // 星级评分（Config: ratingMax/ratingIcon）
	FormFieldSlider    = "slider"    // 滑块（Config: min/max/step/sliderUnit）
	FormFieldSection   = "section"   // 富文本说明块（纯展示，正文存 HelpRich，Label 作小标题）
	FormFieldDivider   = "divider"   // 分割线（纯展示）
)

// FormFieldTypes 全部合法题型，用于保存时白名单校验。
var FormFieldTypes = map[string]bool{
	FormFieldText: true, FormFieldTextarea: true, FormFieldRadio: true,
	FormFieldCheckbox: true, FormFieldFile: true, FormFieldSelect: true,
	FormFieldNumber: true, FormFieldDate: true, FormFieldDatetime: true,
	FormFieldMultifile: true, FormFieldEmail: true, FormFieldPhone: true,
	FormFieldURL: true, FormFieldRating: true, FormFieldSlider: true,
	FormFieldSection: true, FormFieldDivider: true,
}

// FormFieldDisplayOnly 纯展示类型：不收集答案、不计必填、不产出 response。
func FormFieldDisplayOnly(t string) bool {
	return t == FormFieldSection || t == FormFieldDivider
}

// FormFieldUsesOptions 需要 Options 的类型（单选/多选/下拉）。
func FormFieldUsesOptions(t string) bool {
	return t == FormFieldRadio || t == FormFieldCheckbox || t == FormFieldSelect
}

// FormSchema 一份表单模板。
//
//	(subject_type, subject_id) 唯一：每个 SKU/增项选项最多一份
type FormSchema struct {
	Base
	SubjectType string `gorm:"size:20;not null;uniqueIndex:uk_form_subject,priority:1;index" json:"subject_type"`
	SubjectID   uint   `gorm:"not null;uniqueIndex:uk_form_subject,priority:2" json:"subject_id"`
	Title       string `gorm:"size:120;not null" json:"title"`
	Description string `gorm:"size:500" json:"description"`
	// DescriptionRich 表单说明富文本（HTML）；为空则回退纯文本 Description。
	DescriptionRich string `gorm:"type:text" json:"description_rich"`
	IsRequired      bool   `gorm:"not null;default:true" json:"is_required"` // 整张表单是否必填
	SortOrder       int    `gorm:"default:0" json:"sort_order"`
	IsEnabled       bool   `gorm:"not null;default:true" json:"is_enabled"`
}

// FormField 表单字段。
//
//	(schema_id, code) 唯一
type FormField struct {
	Base
	SchemaID    uint   `gorm:"not null;uniqueIndex:uk_form_field,priority:1;index" json:"schema_id"`
	Code        string `gorm:"size:60;not null;uniqueIndex:uk_form_field,priority:2" json:"code"`
	Label       string `gorm:"size:200;not null" json:"label"`
	Type        string `gorm:"size:20;not null" json:"type"`
	Placeholder string `gorm:"size:200" json:"placeholder"`
	HelpText    string `gorm:"size:400" json:"help_text"`
	// HelpRich 题目备注富文本（HTML）；section 类型的正文也存这里。为空则回退纯文本 HelpText。
	HelpRich   string `gorm:"type:text" json:"help_rich"`
	IsRequired bool   `gorm:"not null;default:false" json:"is_required"`
	// Options 仅 radio/checkbox/select 用：JSON [{value,label,label_rich?}, ...]
	Options string `gorm:"type:jsonb;default:'[]'" json:"options"`
	// Config 题型专属参数(JSON)：如 {min,max,step,precision,dateMode,ratingMax,ratingIcon,sliderUnit,multiMax}
	Config string `gorm:"type:jsonb;default:'{}'" json:"config"`
	// MaxLen 仅 text/textarea；0 = 不限
	MaxLen int `gorm:"default:0" json:"max_len"`
	// AcceptMime 仅 file/multifile：逗号分隔（如 image/*,application/pdf）
	AcceptMime string `gorm:"size:200" json:"accept_mime"`
	// MaxSizeKB 仅 file/multifile：0 = 用 file scene 默认
	MaxSizeKB int `gorm:"default:0" json:"max_size_kb"`
	SortOrder int `gorm:"default:0" json:"sort_order"`
}

// FormAttachment 表单引用的下载附件（指向 product_attachments）。
type FormAttachment struct {
	Base
	SchemaID     uint `gorm:"not null;uniqueIndex:uk_form_attachment,priority:1;index" json:"schema_id"`
	AttachmentID uint `gorm:"not null;uniqueIndex:uk_form_attachment,priority:2" json:"attachment_id"`
	SortOrder    int  `gorm:"default:0" json:"sort_order"`
}
