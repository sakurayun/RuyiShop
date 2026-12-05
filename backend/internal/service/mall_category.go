package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// 商品分类服务。无限层级，邻接表存储。
//   - 分类规模小（数十到数百），List() 一次拉全表，前端自行组树
//   - 删除带强校验：有子分类或被商品引用时拒绝（409 由 handler 翻译）

var (
	ErrCategoryNotFound      = errors.New("分类不存在")
	ErrCategoryCodeTaken     = errors.New("分类编码已被占用")
	ErrCategoryHasChildren   = errors.New("该分类下还有子分类")
	ErrCategoryHasProducts   = errors.New("该分类已被商品引用")
	ErrCategoryParentInvalid = errors.New("无效的父级（存在循环或指向自身）")
	ErrCategoryReserved      = errors.New("系统预置分类不可删除或更改编码")
	ErrCategorySuperOnly     = errors.New("该分类仅超管可选用")
	ErrCategoryReorderStale  = errors.New("分类已有变动，请刷新后再排序")
)

// ReservedDeckPluginCategoryCode 与 database.ReservedDeckPluginCategoryCode 相同。
const ReservedDeckPluginCategoryCode = "deck_plugin"

// ReservedApplicationCategoryCode 与 database.ReservedApplicationCategoryCode 相同。
const ReservedApplicationCategoryCode = "application"

// IsReservedCategoryCode 预制分类：不可改 code / 禁用 / 删除。
func IsReservedCategoryCode(code string) bool {
	return code == ReservedDeckPluginCategoryCode ||
		code == ReservedApplicationCategoryCode
}

type CategoryService struct{ db *gorm.DB }

func NewMallCategory(db *gorm.DB) *CategoryService { return &CategoryService{db: db} }

type CategoryInput struct {
	ParentID  *uint  `json:"parent_id"`
	Code      string `json:"code"`
	Name      string `json:"name"`
	IconURL   string `json:"icon_url"`
	SortOrder int    `json:"sort_order"`
	SuperOnly *bool  `json:"super_only"` // nil = 不改（新建时为 false）
}

// CategoryAdminRow 后台列表行：超管额外看到每个分类直接挂着的商品数（删除前心里有数）。
type CategoryAdminRow struct {
	model.ProductCategory
	ProductCount *int64 `json:"product_count,omitempty"`
}

// ListAll 后台用：含禁用，按 sort_order/id 升序。
func (s *CategoryService) ListAll() ([]model.ProductCategory, error) {
	var rows []model.ProductCategory
	err := s.db.Order("sort_order asc, id asc").Find(&rows).Error
	return rows, err
}

// ListForAdmin 后台分类页 / 选择器用：全部分类；超管附带各分类直接挂着的商品数（跨店铺统计，店员不给看）。
func (s *CategoryService) ListForAdmin(actorID uint) ([]CategoryAdminRow, error) {
	rows, err := s.ListAll()
	if err != nil {
		return nil, err
	}
	out := make([]CategoryAdminRow, len(rows))
	for i, r := range rows {
		out[i] = CategoryAdminRow{ProductCategory: r}
	}
	super, err := IsSuperAdmin(s.db, actorID)
	if err != nil || !super {
		return out, err
	}
	var counts []struct {
		CategoryID uint
		N          int64
	}
	if err := s.db.Model(&model.Product{}).
		Select("category_id, count(*) AS n").
		Where("category_id IS NOT NULL").
		Group("category_id").Scan(&counts).Error; err != nil {
		return nil, err
	}
	byID := make(map[uint]int64, len(counts))
	for _, c := range counts {
		byID[c.CategoryID] = c.N
	}
	for i := range out {
		n := byID[out[i].ID]
		out[i].ProductCount = &n
	}
	return out, nil
}

// ListEnabled 公共用：仅启用项。
func (s *CategoryService) ListEnabled() ([]model.ProductCategory, error) {
	var rows []model.ProductCategory
	err := s.db.Where("is_enabled = ?", true).
		Order("sort_order asc, id asc").Find(&rows).Error
	return rows, err
}

// ListVisibleForPublic 公共展示用：在 ListEnabled 基础上再过滤——
//
//	仅当分类（或其任意子孙）下挂着至少一个 status=listed、未隐藏
//	且 SKU 仍有可用库存（stock_total - stock_reserved > 0、且非 hidden）的商品时才返回。
//
// is_hidden 必须排除：否则一个只挂了隐藏商品的分类仍会留在侧边栏里，
// 点进去却是空列表（列表接口已经把隐藏商品过滤掉了）。前台隐藏的店铺同理：不按店铺查时它的商品不算。
//
// 父分类自身可以无商品，只要子孙有命中就保留；这样 sidebar 的层级不会被穿洞。
func (s *CategoryService) ListVisibleForPublic(merchantID uint) ([]model.ProductCategory, error) {
	rows, err := s.ListEnabled()
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return rows, nil
	}

	// 拉出"自带至少一个 listed + in-stock 商品"的 category_id 集合
	type hit struct {
		CategoryID uint `gorm:"column:category_id"`
	}
	var hits []hit
	err = s.db.Raw(`
		SELECT DISTINCT p.category_id AS category_id
		FROM products p
		JOIN merchants m ON m.id = p.merchant_id AND m.is_enabled = true
		WHERE p.status = ?
		  AND p.is_hidden = false
		  AND p.category_id IS NOT NULL
		  AND (? = 0 OR p.merchant_id = ?)
		  AND (? <> 0 OR m.is_hidden = false)
		  AND EXISTS (
		      SELECT 1 FROM skus sk
		      WHERE sk.product_id = p.id
		        AND sk.status IN (?, ?)
		        AND (sk.stock_total - sk.stock_reserved) > 0
		  )
	`, model.ProductStatusListed, merchantID, merchantID, merchantID,
		model.SkuStatusActive, model.SkuStatusSoldOut).Scan(&hits).Error
	if err != nil {
		return nil, err
	}
	if len(hits) == 0 {
		return []model.ProductCategory{}, nil
	}

	// parent 链查找：把命中向上传播到所有祖先（仅在已启用集合内传播）
	parentMap := make(map[uint]*uint, len(rows))
	for _, r := range rows {
		parentMap[r.ID] = r.ParentID
	}
	visible := make(map[uint]bool, len(rows))
	for _, h := range hits {
		cur := h.CategoryID
		for {
			if visible[cur] {
				break // 已经向上标记过
			}
			parentPtr, ok := parentMap[cur]
			if !ok {
				break // 该 id 对应的分类被禁用或已删，链断开
			}
			visible[cur] = true
			if parentPtr == nil {
				break // 顶级
			}
			cur = *parentPtr
		}
	}

	out := make([]model.ProductCategory, 0, len(rows))
	for _, r := range rows {
		if visible[r.ID] {
			out = append(out, r)
		}
	}
	return out, nil
}

func (s *CategoryService) Get(id uint) (*model.ProductCategory, error) {
	var row model.ProductCategory
	if err := s.db.First(&row, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrCategoryNotFound
		}
		return nil, err
	}
	return &row, nil
}

func (s *CategoryService) Create(in CategoryInput) (*model.ProductCategory, error) {
	if strings.TrimSpace(in.Name) == "" || strings.TrimSpace(in.Code) == "" {
		return nil, errors.New("编码和名称不能为空")
	}
	if in.ParentID != nil && *in.ParentID > 0 {
		if _, err := s.Get(*in.ParentID); err != nil {
			return nil, err
		}
	}
	row := model.ProductCategory{
		ParentID:  normalizeParent(in.ParentID),
		Code:      strings.TrimSpace(in.Code),
		Name:      strings.TrimSpace(in.Name),
		IconURL:   in.IconURL,
		SortOrder: in.SortOrder,
		IsEnabled: true,
		SuperOnly: in.SuperOnly != nil && *in.SuperOnly,
	}
	if err := s.db.Create(&row).Error; err != nil {
		if isUniqueViolation(err) {
			return nil, ErrCategoryCodeTaken
		}
		return nil, err
	}
	return &row, nil
}

func (s *CategoryService) Update(id uint, in CategoryInput) (*model.ProductCategory, error) {
	row, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	updates := map[string]any{}
	if strings.TrimSpace(in.Name) != "" {
		updates["name"] = strings.TrimSpace(in.Name)
	}
	if strings.TrimSpace(in.Code) != "" && in.Code != row.Code {
		if IsReservedCategoryCode(row.Code) {
			return nil, ErrCategoryReserved
		}
		updates["code"] = strings.TrimSpace(in.Code)
	}
	updates["icon_url"] = in.IconURL
	updates["sort_order"] = in.SortOrder
	if in.SuperOnly != nil {
		updates["super_only"] = *in.SuperOnly
	}
	// ParentID 改派：禁止设为自己或自己的后代（避免环）。
	if in.ParentID != nil {
		newParent := normalizeParent(in.ParentID)
		if newParent != nil {
			if *newParent == id {
				return nil, ErrCategoryParentInvalid
			}
			descIDs, err := descendantCategoryIDs(s.db, id)
			if err != nil {
				return nil, err
			}
			for _, d := range descIDs {
				if d == *newParent {
					return nil, ErrCategoryParentInvalid
				}
			}
		}
		updates["parent_id"] = newParent
	}
	if err := s.db.Model(row).Updates(updates).Error; err != nil {
		if isUniqueViolation(err) {
			return nil, ErrCategoryCodeTaken
		}
		return nil, err
	}
	return s.Get(id)
}

func (s *CategoryService) SetEnabled(id uint, enabled bool) error {
	row, err := s.Get(id)
	if err != nil {
		return err
	}
	if IsReservedCategoryCode(row.Code) && !enabled {
		return ErrCategoryReserved
	}
	return s.db.Model(&model.ProductCategory{}).Where("id = ?", id).
		Update("is_enabled", enabled).Error
}

// SetSuperOnly 设置「仅超管可选」；includeChildren 时整支（自身 + 全部子孙）一起设。返回改动的分类数。
func (s *CategoryService) SetSuperOnly(id uint, superOnly, includeChildren bool) (int64, error) {
	if _, err := s.Get(id); err != nil {
		return 0, err
	}
	ids := []uint{id}
	if includeChildren {
		var err error
		if ids, err = descendantCategoryIDs(s.db, id); err != nil {
			return 0, err
		}
	}
	res := s.db.Model(&model.ProductCategory{}).
		Where("id IN ? AND super_only <> ?", ids, superOnly).
		Update("super_only", superOnly)
	return res.RowsAffected, res.Error
}

// Reorder 按 ids 的顺序重排同一父级下的分类（sort_order = 10, 20, 30…）。
// ids 必须恰好是该父级下的全部子分类，否则说明前端数据已过期，拒绝以免排出意料外的顺序。
func (s *CategoryService) Reorder(parentID *uint, ids []uint) error {
	parent := normalizeParent(parentID)
	q := s.db.Model(&model.ProductCategory{})
	if parent == nil {
		q = q.Where("parent_id IS NULL")
	} else {
		q = q.Where("parent_id = ?", *parent)
	}
	var siblings []uint
	if err := q.Pluck("id", &siblings).Error; err != nil {
		return err
	}
	if len(siblings) != len(ids) {
		return ErrCategoryReorderStale
	}
	want := make(map[uint]bool, len(siblings))
	for _, id := range siblings {
		want[id] = true
	}
	for _, id := range ids {
		if !want[id] {
			return ErrCategoryReorderStale
		}
		delete(want, id) // 重复的 id 第二次就查不到了
	}
	return s.db.Transaction(func(tx *gorm.DB) error {
		for i, id := range ids {
			if err := tx.Model(&model.ProductCategory{}).Where("id = ?", id).
				Update("sort_order", (i+1)*10).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// AssertCategoryAssignable 操作者能否把商品放进这个分类：0 = 不分类，总是可以；
// 「仅超管可选」的分类只有超管本人能选（OAuth 应用 / 个人访问令牌替超管操作不算，NV-09）。
// 调用方只在分类真的变了的时候检查（已在里面的商品照常编辑）。
func AssertCategoryAssignable(ctx context.Context, db *gorm.DB, actorID, categoryID uint) error {
	if categoryID == 0 {
		return nil
	}
	var cat model.ProductCategory
	if err := db.Select("id", "name", "super_only").First(&cat, categoryID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrCategoryNotFound
		}
		return err
	}
	if !cat.SuperOnly {
		return nil
	}
	super, err := IsSuperAdminDirect(ctx, db, actorID)
	if err != nil {
		return err
	}
	if !super {
		return fmt.Errorf("%w：%s", ErrCategorySuperOnly, cat.Name)
	}
	return nil
}

// Delete 物理删除。有子分类或被商品引用时拒绝。
func (s *CategoryService) Delete(id uint) error {
	row, err := s.Get(id)
	if err != nil {
		return err
	}
	if IsReservedCategoryCode(row.Code) {
		return ErrCategoryReserved
	}
	var children int64
	if err := s.db.Model(&model.ProductCategory{}).
		Where("parent_id = ?", id).Count(&children).Error; err != nil {
		return err
	}
	if children > 0 {
		return ErrCategoryHasChildren
	}
	var products int64
	if err := s.db.Model(&model.Product{}).
		Where("category_id = ?", id).Count(&products).Error; err != nil {
		return err
	}
	if products > 0 {
		return ErrCategoryHasProducts
	}
	return s.db.Delete(&model.ProductCategory{}, id).Error
}

// descendantCategoryIDs 返回 root 自身 + 所有后代 ID。规模小，全表扫一次内存计算。
// 暴露给 mall_product.go 用于"按分类含后代过滤商品"。
func descendantCategoryIDs(db *gorm.DB, root uint) ([]uint, error) {
	var rows []model.ProductCategory
	if err := db.Find(&rows).Error; err != nil {
		return nil, err
	}
	return categoryTreeDescendants(rows, root), nil
}

// categoryTreeDescendants 返回 root 自身 + 所有后代（内存组树）。
func categoryTreeDescendants(rows []model.ProductCategory, root uint) []uint {
	childrenOf := make(map[uint][]uint, len(rows))
	for _, r := range rows {
		var p uint
		if r.ParentID != nil {
			p = *r.ParentID
		}
		childrenOf[p] = append(childrenOf[p], r.ID)
	}
	out := []uint{root}
	stack := []uint{root}
	for len(stack) > 0 {
		head := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, c := range childrenOf[head] {
			out = append(out, c)
			stack = append(stack, c)
		}
	}
	return out
}

func categoryIDSetForCode(db *gorm.DB, code string) (map[uint]struct{}, error) {
	var root model.ProductCategory
	err := db.Where("code = ?", code).First(&root).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return map[uint]struct{}{}, nil
	}
	if err != nil {
		return nil, err
	}
	ids, err := descendantCategoryIDs(db, root.ID)
	if err != nil {
		return nil, err
	}
	out := make(map[uint]struct{}, len(ids))
	for _, id := range ids {
		out[id] = struct{}{}
	}
	return out, nil
}

// DeckPluginCategoryIDSet 预制 deck_plugin 分类及其子孙 ID。
func DeckPluginCategoryIDSet(db *gorm.DB) (map[uint]struct{}, error) {
	return categoryIDSetForCode(db, ReservedDeckPluginCategoryCode)
}

// ApplicationCategoryIDSet 预制 application 分类及其子孙 ID。
func ApplicationCategoryIDSet(db *gorm.DB) (map[uint]struct{}, error) {
	return categoryIDSetForCode(db, ReservedApplicationCategoryCode)
}

// AppEntitlementCategoryIDSet 买到就发累计授权（product_app_entitlements）的商品分类：应用程序。
// 订单、赠送、B站工坊 / 小店兑换、0 元领取、批量派单、默认发放给所有注册用户都按它发授权。
func AppEntitlementCategoryIDSet(db *gorm.DB) (map[uint]struct{}, error) {
	return ApplicationCategoryIDSet(db)
}

// ProductHasAppEntitlement 商品买到后是否发累计授权（应用程序商品）。
func ProductHasAppEntitlement(db *gorm.DB, productID uint) (bool, error) {
	return productInCategorySet(db, productID, AppEntitlementCategoryIDSet)
}

// AnyProductHasAppEntitlement 任一商品买到后发累计授权。
func AnyProductHasAppEntitlement(db *gorm.DB, productIDs []uint) (bool, error) {
	return anyProductInCategorySet(db, productIDs, AppEntitlementCategoryIDSet)
}

// ProductInApplicationCategory 商品是否挂在 application 或其子孙分类上。
func ProductInApplicationCategory(db *gorm.DB, productID uint) (bool, error) {
	return productInCategorySet(db, productID, ApplicationCategoryIDSet)
}

// AnyProductInApplicationCategory 任一商品命中应用程序分类。
func AnyProductInApplicationCategory(db *gorm.DB, productIDs []uint) (bool, error) {
	return anyProductInCategorySet(db, productIDs, ApplicationCategoryIDSet)
}

// anyProductInCategorySet 任一商品挂在 setFn 给出的分类上。
func anyProductInCategorySet(db *gorm.DB, productIDs []uint, setFn func(*gorm.DB) (map[uint]struct{}, error)) (bool, error) {
	if len(productIDs) == 0 {
		return false, nil
	}
	set, err := setFn(db)
	if err != nil {
		return false, err
	}
	if len(set) == 0 {
		return false, nil
	}
	var products []model.Product
	if err := db.Select("id", "category_id").Where("id IN ?", productIDs).Find(&products).Error; err != nil {
		return false, err
	}
	for _, p := range products {
		if p.CategoryID != nil {
			if _, ok := set[*p.CategoryID]; ok {
				return true, nil
			}
		}
	}
	return false, nil
}

func productInCategorySet(db *gorm.DB, productID uint, setFn func(*gorm.DB) (map[uint]struct{}, error)) (bool, error) {
	if productID == 0 {
		return false, nil
	}
	var p model.Product
	if err := db.Select("id", "category_id").First(&p, productID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	if p.CategoryID == nil || *p.CategoryID == 0 {
		return false, nil
	}
	set, err := setFn(db)
	if err != nil {
		return false, err
	}
	_, ok := set[*p.CategoryID]
	return ok, nil
}

// ProductInDeckPluginCategory 商品是否挂在 deck_plugin 或其子孙分类上。
func ProductInDeckPluginCategory(db *gorm.DB, productID uint) (bool, error) {
	if productID == 0 {
		return false, nil
	}
	var p model.Product
	if err := db.Select("id", "category_id").First(&p, productID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	if p.CategoryID == nil || *p.CategoryID == 0 {
		return false, nil
	}
	set, err := DeckPluginCategoryIDSet(db)
	if err != nil {
		return false, err
	}
	_, ok := set[*p.CategoryID]
	return ok, nil
}

// AnyProductInDeckPluginCategory 任一商品命中 Deck 插件分类。
func AnyProductInDeckPluginCategory(db *gorm.DB, productIDs []uint) (bool, error) {
	if len(productIDs) == 0 {
		return false, nil
	}
	set, err := DeckPluginCategoryIDSet(db)
	if err != nil {
		return false, err
	}
	if len(set) == 0 {
		return false, nil
	}
	var products []model.Product
	if err := db.Select("id", "category_id").Where("id IN ?", productIDs).Find(&products).Error; err != nil {
		return false, err
	}
	for _, p := range products {
		if p.CategoryID != nil {
			if _, ok := set[*p.CategoryID]; ok {
				return true, nil
			}
		}
	}
	return false, nil
}

// ProductIDsOutsideDeckPluginCategory 去掉挂在 deck_plugin 及其子孙上的商品 ID。
func ProductIDsOutsideDeckPluginCategory(db *gorm.DB, productIDs []uint) ([]uint, error) {
	if len(productIDs) == 0 {
		return productIDs, nil
	}
	set, err := DeckPluginCategoryIDSet(db)
	if err != nil {
		return nil, err
	}
	if len(set) == 0 {
		return productIDs, nil
	}
	var products []model.Product
	if err := db.Select("id", "category_id").Where("id IN ?", productIDs).Find(&products).Error; err != nil {
		return nil, err
	}
	skip := make(map[uint]struct{}, len(products))
	for _, p := range products {
		if p.CategoryID != nil {
			if _, ok := set[*p.CategoryID]; ok {
				skip[p.ID] = struct{}{}
			}
		}
	}
	if len(skip) == 0 {
		return productIDs, nil
	}
	out := make([]uint, 0, len(productIDs))
	for _, id := range productIDs {
		if _, hit := skip[id]; !hit {
			out = append(out, id)
		}
	}
	return out, nil
}

// ProductIDsOutsideDesktopClientCategories 网页下载 / giftbox 排除 Deck 插件分类。
func ProductIDsOutsideDesktopClientCategories(db *gorm.DB, productIDs []uint) ([]uint, error) {
	return ProductIDsOutsideDeckPluginCategory(db, productIDs)
}

func normalizeParent(p *uint) *uint {
	if p == nil || *p == 0 {
		return nil
	}
	v := *p
	return &v
}
