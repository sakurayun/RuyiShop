package service

import (
	"errors"
	"fmt"

	"github.com/pointshop/backend/internal/model"
	"gorm.io/gorm"
)

// 店铺交付文件的归属（access-control C4）。
//
//   - S6 files.merchant_id：店铺交付场景（merchantFileScenes）的文件在上传时记下所属店铺。
//     网页上传取 X-Merchant-Id（调用者必须是该店写成员，超管可不带店铺）；商品路由下的内部上传
//     （Deck 插件包、补丁安装包）直接用商品所在店铺。
//   - S7 AssertFileInMerchant：商品引用文件（附件 URL、应用制品）写入前，文件必须属于商品所在店铺。
//   - 投递前复核：FileBelongsToMerchant / FileBelongsToProduct（礼包打包、附件下载、安装包下载）。
//   - NV-21：role 场景的原始读取还要求是该店成员（CheckRead）；未绑定店铺的旧文件按上传者所在的店铺判定。
//   - NV-26：删除按当前店铺写成员判定，并拒绝删除仍被商品引用的文件（Delete）。

// merchantFileScenes 店铺交付场景：付费附件、应用安装包、虚拟礼物素材、Deck 插件包。
// 它们都是 role 可见性、只属于某一家店的商品。
//
// 不在内：
//   - mall（商品图 / 媒体）：authenticated 共享内容，同一场景还用于分类图标、新建店铺时的 logo、
//     买家订单表单上传等不属于「当前店铺」的内容；按请求头记店铺会把平台内容记到别家店名下，
//     再交给那家店的管理员删除。它的商品引用由删除前的引用检查保护。
//   - questionnaire-image / questionnaire-attachment：authenticated、嵌在富文本里（没有可校验的引用），
//     平台问卷模板（mall:questionnaire:template，平台权限）也用它们，不属于某一家店。
var merchantFileScenes = map[string]bool{
	"mall-attachment":   true,
	"mall-application":  true,
	"mall-virtual-gift": true,
	"mall-deck-plugin":  true,
}

// MerchantScopedScene 场景的文件是否按店铺归属。
func MerchantScopedScene(code string) bool { return merchantFileScenes[code] }

// MerchantFileSceneCodes 店铺交付场景列表（按字母序，供迁移查询）。
func MerchantFileSceneCodes() []string {
	return []string{"mall-application", "mall-attachment", "mall-deck-plugin", "mall-virtual-gift"}
}

var (
	// ErrUploadMerchantForbidden 请求头里的店铺不存在，或调用者不是它的写成员。errors.Is(ErrUploadForbidden) 为真（403）。
	ErrUploadMerchantForbidden = fmt.Errorf("%w：你不是当前店铺的管理员，不能往这个店铺上传文件", ErrUploadForbidden)
	// ErrUploadMerchantRequired 是多家店的管理员却没有说明传到哪家店（400）。
	ErrUploadMerchantRequired = errors.New("请先在后台选择要上传到的店铺")
	// ErrFileInUse 文件仍被商品引用，不能删除（409）。
	ErrFileInUse = errors.New("文件仍在商品里使用（附件、安装包、Deck 插件包、封面或媒体），请先在商品里移除后再删除")
)

// StoreOption 写入文件时的附加参数。
type StoreOption func(*storeOptions)

type storeOptions struct {
	merchantID uint
}

// ForMerchant 文件归属店铺（只对店铺交付场景生效）。只能传调用方已经校验过的店铺，
// 例如商品路由守卫通过后的商品所在店铺；不要传请求里带来的店铺 id（那要走 UploadScoped / InitDirectUpload）。
func ForMerchant(merchantID uint) StoreOption {
	return func(o *storeOptions) { o.merchantID = merchantID }
}

func collectStoreOptions(opts []StoreOption) storeOptions {
	var o storeOptions
	for _, fn := range opts {
		if fn != nil {
			fn(&o)
		}
	}
	return o
}

// merchantColumn 写进 files.merchant_id 的值：只有店铺交付场景才记。
func merchantColumn(sceneCode string, merchantID uint) *uint {
	if merchantID == 0 || !MerchantScopedScene(sceneCode) {
		return nil
	}
	id := merchantID
	return &id
}

// resolveUploadMerchant 网页上传时文件归属的店铺（S6）。requested 是 X-Merchant-Id（0 = 没带）。
//   - 非店铺交付场景：不绑定。
//   - 带了店铺：店铺必须存在，调用者必须是它的 owner / admin（超管放行），否则 ErrUploadMerchantForbidden。
//   - 没带：超管不绑定；只在一家店有写权限的人记到那家店；在多家店有写权限的必须说明（ErrUploadMerchantRequired）；
//     没有任何店铺写权限的（平台自定义角色）不绑定。
func (s *FileService) resolveUploadMerchant(scene *model.FileScene, userID, requested uint) (uint, error) {
	if scene == nil || !MerchantScopedScene(scene.Code) {
		return 0, nil
	}
	if requested > 0 {
		var n int64
		if err := s.db.Model(&model.Merchant{}).Where("id = ?", requested).Count(&n).Error; err != nil {
			return 0, err
		}
		if n == 0 {
			return 0, ErrUploadMerchantForbidden
		}
		ok, err := CanAccessMerchant(s.db, userID, requested, MerchantActionWrite)
		if err != nil {
			return 0, err
		}
		if !ok {
			return 0, ErrUploadMerchantForbidden
		}
		return requested, nil
	}
	scope, err := MerchantScopeForUser(s.db, userID, MerchantActionWrite)
	if err != nil {
		return 0, err
	}
	if scope.Super {
		return 0, nil
	}
	switch len(scope.MerchantIDs) {
	case 0:
		return 0, nil
	case 1:
		return scope.MerchantIDs[0], nil
	default:
		return 0, ErrUploadMerchantRequired
	}
}

func isMerchantMember(db *gorm.DB, userID, merchantID uint) (bool, error) {
	if userID == 0 || merchantID == 0 {
		return false, nil
	}
	var n int64
	err := db.Model(&model.MerchantMember{}).Where("user_id = ? AND merchant_id = ?", userID, merchantID).Count(&n).Error
	return n > 0, err
}

// productMerchantID 商品所在店铺。
func productMerchantID(db *gorm.DB, productID uint) (uint, error) {
	var p model.Product
	if err := db.Select("id", "merchant_id").First(&p, productID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, ErrProductNotFound
		}
		return 0, err
	}
	return p.MerchantID, nil
}

// AssertFileInMerchant S7：把文件挂到商品上（附件 URL、应用制品）之前，确认它属于商品所在店铺 merchantID。
//   - 文件已绑定店铺：必须就是这家店；
//   - 操作者是超管：放行；
//   - 旧文件（未绑定店铺）：只有上传者当前仍是这家店的成员才放行。
//
// 其余一律 ErrFileNotFound（与文件不存在同一说法，不暴露别家店的文件）。
func AssertFileInMerchant(db *gorm.DB, f *model.File, merchantID, actorID uint) error {
	if f == nil {
		return ErrFileNotFound
	}
	if f.MerchantID != nil && merchantID != 0 && *f.MerchantID == merchantID {
		return nil
	}
	if actorID != 0 {
		super, err := IsSuperAdmin(db, actorID)
		if err != nil {
			return err
		}
		if super {
			return nil
		}
	}
	if f.MerchantID == nil {
		ok, err := isMerchantMember(db, f.OwnerID, merchantID)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
	}
	return ErrFileNotFound
}

// assertFileInProduct S7，店铺取商品所在店铺。
func assertFileInProduct(db *gorm.DB, f *model.File, productID, actorID uint) error {
	mid, err := productMerchantID(db, productID)
	if err != nil {
		return err
	}
	return AssertFileInMerchant(db, f, mid, actorID)
}

// FileBelongsToMerchant 投递前复核：商品里存着的文件引用是否属于商品所在店铺 merchantID。
// 用于礼包打包、附件下载、安装包 / 更新包下载；不符时调用方跳过并记日志。
//   - 已绑定店铺：是这家店；或文件是超管上传的（超管可以把自己的文件放到任意店铺的商品上，见 S7）。
//   - 未绑定的旧文件：没有证据表明它来自别家店就放行——上传者匿名、是这家店的成员，或当前不属于任何店铺
//     （已离开的成员、超管）。上传者只是别家店的成员时视为别家店的文件。
func FileBelongsToMerchant(db *gorm.DB, f *model.File, merchantID uint) (bool, error) {
	if f == nil {
		return false, nil
	}
	if f.MerchantID != nil {
		if *f.MerchantID == merchantID {
			return true, nil
		}
		if f.OwnerID == 0 {
			return false, nil
		}
		return IsSuperAdmin(db, f.OwnerID)
	}
	if f.OwnerID == 0 {
		return true, nil
	}
	shops, err := merchantsOfUser(db, f.OwnerID)
	if err != nil {
		return false, err
	}
	if len(shops) == 0 {
		return true, nil
	}
	for _, id := range shops {
		if id == merchantID {
			return true, nil
		}
	}
	return false, nil
}

// merchantsOfUser 用户当前所在的店铺（任意角色）。
func merchantsOfUser(db *gorm.DB, userID uint) ([]uint, error) {
	var shops []uint
	err := db.Model(&model.MerchantMember{}).Where("user_id = ?", userID).
		Distinct().Pluck("merchant_id", &shops).Error
	return shops, err
}

// FileBelongsToProduct FileBelongsToMerchant，店铺取商品所在店铺。
func FileBelongsToProduct(db *gorm.DB, f *model.File, productID uint) (bool, error) {
	mid, err := productMerchantID(db, productID)
	if err != nil {
		return false, err
	}
	return FileBelongsToMerchant(db, f, mid)
}

// mallOperatorRole 平台「商城运营」角色：跨店查看商品、处理订单（seed.go mallOperatorPermissionCodes）。
const mallOperatorRole = "mall_operator"

func hasRole(db *gorm.DB, userID uint, code string) (bool, error) {
	var n int64
	err := db.Table("user_roles ur").
		Joins("JOIN roles r ON r.id = ur.role_id").
		Where("ur.user_id = ? AND r.code = ?", userID, code).
		Count(&n).Error
	return n > 0, err
}

// canReadMerchantFile NV-21：role 场景里绑定了店铺的文件，除了场景的 read_perm 还要能看这家店——
// 该店成员（任意角色）、超管，或跨店的平台角色（商城运营、文件管理 file:read）。
// 店铺管理员 / 店员的全局角色带着 mall:product:read、mall:order:read，只凭它们不能读别家店的文件。
func (s *FileService) canReadMerchantFile(userID, merchantID uint) (bool, error) {
	ok, err := CanAccessMerchant(s.db, userID, merchantID, MerchantActionRead)
	if err != nil || ok {
		return ok, err
	}
	return s.canReadAcrossShops(userID)
}

// canReadAcrossShops 跨店读取店铺交付文件的平台角色：超管、商城运营、文件管理 file:read。
func (s *FileService) canReadAcrossShops(userID uint) (bool, error) {
	if ok, err := IsSuperAdmin(s.db, userID); err != nil || ok {
		return ok, err
	}
	if ok, err := hasRole(s.db, userID, mallOperatorRole); err != nil || ok {
		return ok, err
	}
	return HasPerm(s.db, userID, "file:read")
}

// canReadLegacyMerchantFile 店铺交付场景里未绑定店铺的旧文件（files.merchant_id 为空）：与投递复核
// （FileBelongsToMerchant）同一判定——上传者只属于别家店、而读取者不在其中任何一家时视为别家店的文件，拒绝
// （跨店的平台角色除外）。上传者匿名、当前不属于任何店铺（已离开的成员、超管），或与读取者同在某家店时维持原判定。
func (s *FileService) canReadLegacyMerchantFile(userID, uploaderID uint) (bool, error) {
	if uploaderID == 0 {
		return true, nil
	}
	shops, err := merchantsOfUser(s.db, uploaderID)
	if err != nil {
		return false, err
	}
	if len(shops) == 0 {
		return true, nil
	}
	var n int64
	if err := s.db.Model(&model.MerchantMember{}).Where("user_id = ? AND merchant_id IN ?", userID, shops).
		Count(&n).Error; err != nil {
		return false, err
	}
	if n > 0 {
		return true, nil
	}
	return s.canReadAcrossShops(userID)
}

// authorizeDelete NV-26：谁能删这个文件。
//   - 绑定了店铺：当前是这家店的 owner / admin（超管放行），或有平台文件管理权限 file:delete；
//     上传者本人不再单独放行（被移除 / 降级的成员不能再删店里的交付文件）。不符返回 ErrFileNotFound。
//   - 未绑定：与以前一样，上传者本人或 file:delete。
func (s *FileService) authorizeDelete(f *model.File, operatorID uint) error {
	if f.MerchantID != nil {
		ok, err := CanAccessMerchant(s.db, operatorID, *f.MerchantID, MerchantActionWrite)
		if err != nil {
			return err
		}
		if ok {
			return nil
		}
		ok, err = HasPerm(s.db, operatorID, "file:delete")
		if err != nil {
			return err
		}
		if !ok {
			return ErrFileNotFound
		}
		return nil
	}
	if f.OwnerID == operatorID {
		return nil
	}
	ok, err := HasPerm(s.db, operatorID, "file:delete")
	if err != nil {
		return err
	}
	if !ok {
		return ErrReadForbidden
	}
	return nil
}

// fileReferences 商品里引用文件的位置：按数值 id 引用的，和按 /api/v1/files/{public_id} 地址引用的。
var (
	fileRefsByID = []struct{ table, column string }{
		{"product_app_assets", "file_id"},
		{"product_deck_plugin_releases", "file_id"},
	}
	fileRefsByURL = []struct{ table, column string }{
		{"product_attachments", "url"}, // 交付表单附件引用的也是 product_attachments
		{"product_media", "url"},
		{"products", "cover_url"},
		{"skus", "cover_url"},
		{"product_addon_options", "cover_url"},
		{"spec_options", "swatch_url"},
	}
)

// fileInUse NV-26：文件是否仍被商品引用（附件、应用制品、Deck 插件包、媒体、
// 商品 / SKU / 增项封面与规格色块）。富文本（商品详情等）里嵌的链接不在内。
func fileInUse(tx *gorm.DB, f *model.File) (bool, error) {
	for _, r := range fileRefsByID {
		var used bool
		if err := tx.Raw("SELECT EXISTS (SELECT 1 FROM "+r.table+" WHERE "+r.column+" = ?)", f.ID).Scan(&used).Error; err != nil {
			return false, err
		}
		if used {
			return true, nil
		}
	}
	if f.PublicID == "" {
		return false, nil
	}
	like := "%" + fileURLOf(f.PublicID) + "%"
	for _, r := range fileRefsByURL {
		var used bool
		if err := tx.Raw("SELECT EXISTS (SELECT 1 FROM "+r.table+" WHERE "+r.column+" LIKE ?)", like).Scan(&used).Error; err != nil {
			return false, err
		}
		if used {
			return true, nil
		}
	}
	return false, nil
}
