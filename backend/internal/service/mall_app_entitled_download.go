package service

import (
	"context"
	"errors"

	"github.com/pointshop/backend/internal/model"
)

// 按授权下载安装包：只要用户对应用程序商品有有效授权（订单购买、默认发放、后台手动发放都算，
// 与「检查更新」同一套判定），就能在商品页下载安装包，不再要求一张订单。
// 订单详情页的交付面板（BuyerBundle）保持不变。

// EntitledAppBundle 商品页「下载安装包」面板的数据。Entitled=false 时不返回安装包。
type EntitledAppBundle struct {
	Entitled bool            `json:"entitled"`
	License  *AppLicenseView `json:"license,omitempty"`
	// Endpoint 桌面端检查更新的地址模板（登录账号后由客户端自动带上凭据）。
	Endpoint string          `json:"endpoint,omitempty"`
	Assets   []BuyerAppAsset `json:"assets"`
}

// EntitledInstallers 当前用户在该商品上的授权与可下载的安装包。
// 不是应用程序商品、没有授权或授权已过期时返回 Entitled=false（不报错），前端据此不显示面板。
func (s *AppService) EntitledInstallers(ctx context.Context, productCode string, userID uint, publicBase string) (*EntitledAppBundle, error) {
	out := &EntitledAppBundle{Assets: []BuyerAppAsset{}}
	if userID == 0 {
		return out, nil
	}
	prod, err := s.resolveApplicationProduct(productCode)
	if errors.Is(err, ErrProductNotFound) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	view, err := s.appLicenseForProduct(ctx, userID, *prod)
	if err != nil {
		return nil, err
	}
	if view.Purchased {
		out.License = view
	}
	// 下载直链走 /mall/apps/:code/artifacts，要求商品在售；下架后只保留授权信息。
	if !view.Active || prod.Status != model.ProductStatusListed {
		return out, nil
	}
	out.Entitled = true
	out.Endpoint = appUpdateEndpoint(publicBase, prod.Code)
	assets, err := s.publishedInstallers(ctx, []uint{prod.ID}, map[uint]model.Product{prod.ID: *prod})
	if err != nil {
		return nil, err
	}
	out.Assets = assets
	return out, nil
}

// EntitledInstallerLink 为有授权的用户签发某个安装包的短期下载直链。
func (s *AppService) EntitledInstallerLink(ctx context.Context, productCode string, userID, assetID uint, publicBase string, meta ...AppDownloadMeta) (string, error) {
	return s.webInstallerLink(ctx, userID, assetID, publicBase, "product", "", meta, func() (*model.ProductAppAsset, string, error) {
		prod, err := s.entitledApp(ctx, productCode, userID, "", true)
		if err != nil {
			return nil, "", err
		}
		asset, err := s.publishedInstaller(ctx, []uint{prod.ID}, assetID)
		return asset, prod.Code, err
	})
}
