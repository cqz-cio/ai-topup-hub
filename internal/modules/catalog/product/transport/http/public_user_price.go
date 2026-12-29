package producthttp

import (
	"errors"
	productcontract "github.com/dujiao-next/internal/modules/catalog/product/contract"
	productdomain "github.com/dujiao-next/internal/modules/catalog/product/domain"
	productpresenter "github.com/dujiao-next/internal/modules/catalog/product/transport/presenter"
	memberleveldomain "github.com/dujiao-next/internal/modules/memberlevel/domain"
	xchannel "github.com/dujiao-next/internal/modules/xchannel/transport/http"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/gin-gonic/gin"
	"strings"
)

func (h *PublicHandler) userPricesForRequest(c *gin.Context) (map[[2]uint]money.Amount, bool) {
	if h.memberLevels == nil || c.GetUint("user_id") == 0 || isResellerTenant(tenantFromRequest(c)) {
		return nil, true
	}
	rows, err := h.memberLevels.GetUserPrices(c.GetUint("user_id"))
	if err != nil {
		ginutil.RespondError(c, response.CodeInternal, "error.product_fetch_failed", err)
		return nil, false
	}
	prices := make(map[[2]uint]money.Amount, len(rows))
	for _, row := range rows {
		prices[[2]uint{row.ProductID, row.SKUID}] = row.PriceAmount
	}
	return prices, true
}

// Only the authenticated customer's rows are applied, after ordinary pricing.
// The retail amount is kept separately for cart snapshots and account switching.
func applyUserProductPrices(product *productpresenter.Product, prices map[[2]uint]money.Amount, displaySKUID uint) {
	active, personalized := 0, 0
	for i := range product.SKUs {
		sku := &product.SKUs[i]
		if !sku.IsActive {
			continue
		}
		active++
		price, found := prices[[2]uint{product.ID, sku.ID}]
		if !found {
			price, found = prices[[2]uint{product.ID, 0}]
		}
		if !found {
			continue
		}
		personalized++
		retail := sku.PriceAmount
		sku.RetailPriceAmount = &retail
		sku.UserPriceAmount = &price
		sku.PriceAmount = price
		sku.EffectivePriceAmount = &price
		sku.MemberPriceAmount = nil
		sku.PromotionPriceAmount = nil
		if sku.ID == displaySKUID {
			productRetail := product.PriceAmount
			product.RetailPriceAmount = &productRetail
			product.UserPriceAmount = &price
			product.PriceAmount = price
			product.EffectivePriceAmount = &price
			product.PromotionPriceAmount = nil
			product.PromotionID = nil
			product.PromotionName = ""
			product.PromotionType = ""
		}
	}
	if active > 0 && active == personalized {
		product.MemberPrices = nil
		product.PricingMemberLevelID = 0
		product.WholesalePrices = nil
		product.PromotionRules = nil
	}
}

type restrictedProductList interface {
	ListPublicByIDs(categoryID, search string, page, pageSize int, ids []uint) ([]productdomain.Product, int64, error)
}

// Always select the price book from the verified account. Return false only
// when the existing ordinary catalog should handle the request.
func (h *PublicHandler) serveXCatalog(c *gin.Context, detail bool) bool {
	uid := c.GetUint("user_id")
	if uid == 0 || h.memberLevels == nil {
		return false
	}
	prices, err := h.memberLevels.XCatalogForUser(uid)
	if err != nil {
		ginutil.RespondError(c, response.CodeInternal, "error.product_fetch_failed", err)
		return true
	}
	if prices == nil {
		return false
	}
	tenant := tenantFromRequest(c)
	if isResellerTenant(tenant) || tenant.Unavailable {
		ginutil.RespondError(c, response.CodeNotFound, "error.product_not_found", nil)
		return true
	}
	var products []productdomain.Product
	var total int64
	page, size := ginutil.ParsePagination(c)
	if detail {
		slug := c.Param("slug")
		if resolver, ok := h.products.(interface{ ResolvePublicSlug(string) (string, error) }); ok {
			slug, err = resolver.ResolvePublicSlug(slug)
		}
		if err == nil {
			var product *productdomain.Product
			product, err = h.products.GetPublicBySlugForTenant(tenant, slug)
			if product != nil {
				products = []productdomain.Product{*product}
			}
		}
	} else if len(prices) > 0 {
		reader, ok := h.products.(restrictedProductList)
		if !ok {
			ginutil.RespondError(c, response.CodeInternal, "error.product_fetch_failed", nil)
			return true
		}
		ids := make([]uint, 0, len(prices))
		for id := range prices {
			ids = append(ids, id)
		}
		products, total, err = reader.ListPublicByIDs(c.Query("category_id"), strings.TrimSpace(c.Query("search")), page, size, ids)
	}
	if err == nil && len(products) > 0 {
		err = h.products.ApplyAutoStockCounts(products)
	}
	if err != nil {
		if errors.Is(err, productcontract.ErrNotFound) || errors.Is(err, productcontract.ErrResellerProductNotListed) {
			ginutil.RespondError(c, response.CodeNotFound, "error.product_not_found", nil)
		} else {
			ginutil.RespondError(c, response.CodeInternal, "error.product_fetch_failed", err)
		}
		return true
	}
	result := make([]productpresenter.Product, 0, len(products))
	for _, p := range products {
		item, ok, err := h.xProduct(p, prices)
		if err != nil {
			ginutil.RespondError(c, response.CodeInternal, "error.product_fetch_failed", err)
			return true
		}
		if ok {
			result = append(result, item)
		}
	}
	if !detail {
		response.SuccessWithPage(c, result, response.BuildPagination(page, size, total))
		return true
	}
	if len(result) != 1 {
		ginutil.RespondError(c, response.CodeNotFound, "error.product_not_found", nil)
		return true
	}
	result[0].RelatedPosts, _ = h.loadRelatedPostCards(c.Request.Context(), result[0].ID)
	response.Success(c, result[0])
	xchannel.ProductViewed(c, uid)
	return true
}

// Filter before computing stock, default selection or promotions. No retail
// snapshot, tier discount, personal override or hidden SKU travels to the client.
func (h *PublicHandler) xProduct(p productdomain.Product, prices memberleveldomain.XCatalog) (productpresenter.Product, bool, error) {
	all := p.SKUs
	p.SKUs = nil
	p.WholesalePrices = nil
	for _, sku := range all {
		if amount, ok := prices.Price(p.ID, sku.ID); ok && sku.IsActive {
			sku.PriceAmount = amount
			p.SKUs = append(p.SKUs, sku)
		}
	}
	if len(p.SKUs) == 0 || !p.IsActive {
		return productpresenter.Product{}, false, nil
	}
	p.PriceAmount = p.SKUs[0].PriceAmount
	item, err := h.decoratePublicProduct(&p, nil)
	if err != nil {
		return productpresenter.Product{}, false, err
	}
	item.UserPriceAmount = &item.PriceAmount
	for n := range item.SKUs {
		item.SKUs[n].UserPriceAmount = &item.SKUs[n].PriceAmount
	}
	return item, true, nil
}
