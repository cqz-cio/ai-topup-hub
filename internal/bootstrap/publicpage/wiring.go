package publicpagewiring

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dujiao-next/internal/app/container"
	"github.com/dujiao-next/internal/constants"
	categorydomain "github.com/dujiao-next/internal/modules/catalog/category/domain"
	productcontract "github.com/dujiao-next/internal/modules/catalog/product/contract"
	producthttp "github.com/dujiao-next/internal/modules/catalog/product/transport/http"
	productpresenter "github.com/dujiao-next/internal/modules/catalog/product/transport/presenter"
	contentcontract "github.com/dujiao-next/internal/modules/content/contract"
	contenthttp "github.com/dujiao-next/internal/modules/content/transport/http"
	resellerapp "github.com/dujiao-next/internal/modules/reseller/application"
	reseller "github.com/dujiao-next/internal/modules/reseller/contract"
	settings "github.com/dujiao-next/internal/modules/settings/application"
	"github.com/dujiao-next/internal/platform/http/publicpage"
	"github.com/dujiao-next/internal/platform/publiccontent"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

type publicProductReader interface {
	ReadAnonymousProduct(context.Context, string) (productpresenter.Product, error)
}
type categoryReader interface {
	ListActive() ([]categorydomain.Category, error)
}
type catalogReader interface {
	ListAnonymousProductSlugs(context.Context, string, int, int) ([]string, int64, error)
}

type settingsReader interface {
	GetByKey(string) (jsonmap.JSON, error)
	GetSiteCurrency(string) (string, error)
}

type source struct {
	catalogLinks func(context.Context, map[string]string) (map[string]string, error)
	products     publicProductReader
	categories   categoryReader
	catalog      catalogReader
	posts        *contenthttp.PublicHandler
	settings     settingsReader
	overlay      *resellerapp.SiteConfigService
}

func New(c *container.Container, products *producthttp.PublicHandler, posts *contenthttp.PublicHandler) *publicpage.Handler {
	handler := publicpage.New(&source{products: products, categories: c.CategoryService, catalog: products, posts: posts, settings: c.SettingService, overlay: c.ResellerSiteConfigService, catalogLinks: c.ProductRepo.PublicCatalogLinks})
	if path := strings.TrimSpace(os.Getenv("PUBLIC_STOREFRONT_DIR")); path != "" {
		handler.WithAssets(os.DirFS(path))
	}
	return handler
}

func (s *source) PrepareContext(ctx context.Context) (context.Context, error) {
	if !isMainSite(ctx) || s.catalogLinks == nil {
		return publiccontent.WithCatalogLinks(ctx, map[string]string{}), nil
	}
	links, err := s.catalogLinks(ctx, publiccontent.GPTRecharge().CatalogIdentities)
	if err != nil {
		return ctx, err
	}
	return publiccontent.WithCatalogLinks(ctx, links), nil
}

func (s *source) Site(ctx context.Context) (publicpage.Site, error) {
	data, err := s.publicConfig(ctx, false)
	if err != nil {
		return publicpage.Site{}, err
	}
	currency, err := s.settings.GetSiteCurrency("CNY")
	if err != nil {
		return publicpage.Site{}, err
	}
	brand, seo := configMap(data["brand"]), configMap(data["seo"])
	name, origin := metadataText(brand["site_name"]), metadataText(brand["site_url"])
	if name == "" {
		name = metadataText(seo["title"])
	}
	site := publicpage.Site{Name: name, URL: origin, Currency: currency, Logo: metadataText(brand["site_logo"]), Description: metadataText(seo["description"])}
	site.CatalogLinks = publiccontent.CatalogLinks(ctx)
	site.Icon, site.DefaultImage = metadataText(brand["site_icon"]), metadataText(seo["default_og_image"])
	if isMainSite(ctx) {
		site.ReturnPolicyPath = publiccontent.DeliveryAndReturns().Path
		assets := publiccontent.PublicSEOAssets()
		if site.Logo == assets.LegacyLogo {
			site.Logo = assets.Logo
		}
		if site.Icon == "" || site.Icon == assets.LegacyLogo {
			site.Icon = assets.Icon
		}
		if site.DefaultImage == assets.LegacyLogo || site.DefaultImage == assets.Logo || publicpage.RasterShareURL("https://www.qzweb.cloud", site.DefaultImage) == "" {
			site.DefaultImage = assets.ShareImage
		}
	}
	site.FooterCategories, err = s.footerCategories(ctx)
	if err != nil {
		return publicpage.Site{}, err
	}
	return site, nil
}

func (s *source) Product(ctx context.Context, slug string) (publicpage.Page, error) {
	if isMainSite(ctx) && "/products/"+slug == publiccontent.Pro100().Path {
		return s.pro100Selection(ctx)
	}
	p, err := s.products.ReadAnonymousProduct(ctx, slug)
	if errors.Is(err, productcontract.ErrNotFound) || errors.Is(err, productcontract.ErrResellerProductNotListed) {
		return publicpage.Page{}, publicpage.ErrNotFound
	}
	if err != nil {
		return publicpage.Page{}, err
	}
	if p.Slug != slug {
		return publicpage.Page{}, publicpage.Redirect{Path: "/products/" + url.PathEscape(p.Slug)}
	}
	price := p.PriceAmount
	if p.EffectivePriceAmount != nil {
		price = *p.EffectivePriceAmount
	}
	page := publicpage.Page{Kind: "product", Path: "/products/" + url.PathEscape(p.Slug), Title: localized(p.Title), Summary: localized(p.Description), Content: localized(p.Content), Price: price.String(), Category: localized(p.Category.Name), Images: p.Images, Availability: "https://schema.org/InStock"}
	if p.Category.Slug != "" {
		page.CategoryPath = "/categories/" + url.PathEscape(p.Category.Slug)
	}
	if isMainSite(ctx) {
		guide := publiccontent.GPTRecharge().Resolve(publiccontent.CatalogLinks(ctx))
		if p.FulfillmentType == "auto" && p.Category.Slug == guide.CategorySlug && publiccontent.IsPro100Title(page.Title) {
			guide = guide.WithPro100Selection()
		}
		page.Content = guide.AppendRelated(guide.RewriteLinks(page.Content, publiccontent.CatalogLinks(ctx)), page.Kind, p.Slug, p.Category.Slug)
		page.Content = publiccontent.DeliveryAndReturns().AppendLink(page.Content)
		if cluster := publiccontent.RelatedProductCluster(p.Slug, p.SlugAliases); cluster.Key != "" {
			page.RelatedProducts, err = s.grokAlternatives(ctx, p)
			if err != nil {
				return publicpage.Page{}, err
			}
			page.RelatedProductsTitle = cluster.Title
		}
	}
	page.SEOTitle = metadataText(p.SeoMeta["title"])
	page.SEODescription = metadataText(p.SeoMeta["description"])
	page.ShareImage = metadataText(p.SeoMeta["og_image"])
	page.ShareImageWidth, page.ShareImageHeight = metadataDimension(p.SeoMeta["og_image_width"]), metadataDimension(p.SeoMeta["og_image_height"])
	if p.IsSoldOut {
		page.Availability = "https://schema.org/OutOfStock"
	}
	for _, sku := range p.SKUs {
		if !sku.IsActive {
			continue
		}
		keys := make([]string, 0, len(sku.SpecValues))
		for key := range sku.SpecValues {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		var specs []string
		for _, key := range keys {
			if value, ok := sku.SpecValues[key].(string); ok {
				specs = append(specs, key+"："+value)
			}
		}
		if len(specs) == 0 {
			continue
		}
		skuPrice := sku.PriceAmount
		if sku.EffectivePriceAmount != nil {
			skuPrice = *sku.EffectivePriceAmount
		}
		page.Facts = append(page.Facts, publicpage.Fact{Name: strings.Join(specs, " / "), Value: skuPrice.String()})
	}
	for _, post := range p.RelatedPosts {
		page.Links = append(page.Links, publicpage.Link{Title: localized(post.Title), Path: "/blog/" + url.PathEscape(post.Slug)})
	}
	return page, nil
}

func (s *source) grokAlternatives(ctx context.Context, current productpresenter.Product) ([]publicpage.Item, error) {
	cluster := publiccontent.RelatedProductCluster(current.Slug, current.SlugAliases)
	// This small category is read once through the anonymous batch projection.
	rows, _, err := s.catalogProducts(ctx, strconv.Itoa(int(current.Category.ID)), 1, 100)
	if err != nil {
		return nil, err
	}
	var items []publicpage.Item
	for _, item := range rows {
		if item.ID == current.ID || item.Slug == current.Slug || !cluster.Contains(item.Slug, item.SlugAliases) {
			continue
		}
		price := item.PriceAmount
		if item.EffectivePriceAmount != nil {
			price = *item.EffectivePriceAmount
		}
		availability := "https://schema.org/InStock"
		if item.IsSoldOut {
			availability = "https://schema.org/OutOfStock"
		}
		items = append(items, publicpage.Item{Title: localized(item.Title), Path: "/products/" + url.PathEscape(item.Slug), Price: price.String(), Availability: availability})
	}
	return items, nil
}

func (s *source) Post(ctx context.Context, slug string) (publicpage.Page, error) {
	p, err := s.posts.ReadPublishedPost(ctx, slug)
	if errors.Is(err, contentcontract.ErrNotFound) {
		return publicpage.Page{}, publicpage.ErrNotFound
	}
	if err != nil {
		return publicpage.Page{}, err
	}
	page := publicpage.Page{Kind: "article", Path: "/blog/" + url.PathEscape(p.Slug), Title: localized(p.Title), Summary: localized(p.Summary), Content: localized(p.Content), PublishedAt: p.PublishedAt}
	if p.Type == "notice" {
		page.Kind = "notice"
	}
	if isMainSite(ctx) {
		guide := publiccontent.GPTRecharge().Resolve(publiccontent.CatalogLinks(ctx))
		if page.Kind == "article" && p.Slug == publiccontent.Pro100().RelatedArticle {
			guide = guide.WithPro100Selection()
		}
		page.Content = guide.AppendRelated(guide.RewriteLinks(page.Content, publiccontent.CatalogLinks(ctx)), page.Kind, p.Slug, "")
		page.Editorial = isEditorial(p.Slug)
	}
	if p.Thumbnail != "" {
		page.Images = []string{p.Thumbnail}
	}
	for _, product := range p.RelatedProducts {
		// Recheck tenant visibility; an article relation alone is not publication permission.
		item, err := s.products.ReadAnonymousProduct(ctx, product.Slug)
		if err == nil {
			page.Links = append(page.Links, publicpage.Link{Title: localized(item.Title), Path: "/products/" + url.PathEscape(item.Slug)})
		}
	}
	return page, nil
}

func isMainSite(ctx context.Context) bool {
	tenant, ok := reseller.TenantFromContext(ctx)
	return !ok || (tenant.IsMain && !tenant.Unavailable)
}

// Category uses live, publicly listed products. The anonymous detail projection
// remains responsible for stock masking, tenant visibility and current pricing.
func (s *source) Category(ctx context.Context, slug string) (publicpage.Page, error) {
	requested := slug
	if resolver, ok := s.categories.(interface{ ResolvePublicSlug(string) (string, error) }); ok {
		canonical, err := resolver.ResolvePublicSlug(slug)
		if err != nil {
			return publicpage.Page{}, err
		}
		slug = canonical
	}
	categories, err := s.categories.ListActive()
	if err != nil {
		return publicpage.Page{}, err
	}
	var category *categorydomain.Category
	for i := range categories {
		if categories[i].Slug == slug {
			category = &categories[i]
			break
		}
	}
	if category == nil {
		return publicpage.Page{}, publicpage.ErrNotFound
	}
	page := publicpage.Page{Kind: "category", Path: "/categories/" + url.PathEscape(slug), Title: publiccontent.CategoryTitle(localized(category.NameJSON))}
	page.Items, err = s.catalogItems(ctx, strconv.FormatUint(uint64(category.ID), 10))
	if err != nil {
		return publicpage.Page{}, err
	}
	if len(page.Items) == 0 {
		return publicpage.Page{}, publicpage.ErrNotFound
	}
	if requested != category.Slug {
		return publicpage.Page{}, publicpage.Redirect{Path: page.Path}
	}
	page.ShareImage = metadataText(category.SeoMetaJSON["og_image"])
	if category.Icon != "" {
		page.Images = []string{category.Icon}
	}
	page.ShareImageWidth, page.ShareImageHeight = metadataDimension(category.SeoMetaJSON["og_image_width"]), metadataDimension(category.SeoMetaJSON["og_image_height"])
	page.SEOTitle, page.SEODescription = metadataText(category.SeoMetaJSON["title"]), metadataText(category.SeoMetaJSON["description"])
	sort.SliceStable(page.Items, func(i, j int) bool {
		a, _ := decimal.NewFromString(page.Items[i].Price)
		b, _ := decimal.NewFromString(page.Items[j].Price)
		return a.LessThan(b)
	})
	guide := publiccontent.GPTRecharge().Resolve(publiccontent.CatalogLinks(ctx))
	if slug == guide.CategorySlug && isMainSite(ctx) {
		page.Title, page.SEOTitle, page.Summary, page.Content = guide.Title, guide.SEOTitle, guide.Summary, guide.HTML()
		page.SEODescription = guide.SEODescription
	} else if publiccontent.NeedsDescription(page.SEODescription, page.Title) {
		names := make([]string, 0, len(page.Items))
		for _, item := range page.Items {
			names = append(names, item.Title)
		}
		page.SEODescription = publiccontent.CatalogDescription(localized(category.NameJSON), names)
	}
	return page, nil
}

// Matches the storefront's first-visit language. A visitor's saved language
// continues to be applied by the client; documents never depend on cookies/UA.
func localized(values jsonmap.JSON) string {
	for _, language := range []string{"zh-CN", "en-US"} {
		if value, ok := values[language].(string); ok && strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

// Older catalog records may store a plain string instead of localized metadata.
func metadataText(value interface{}) string {
	switch v := value.(type) {
	case string:
		return strings.TrimSpace(v)
	case map[string]interface{}:
		return localized(jsonmap.JSON(v))
	case jsonmap.JSON:
		return localized(v)
	default:
		return ""
	}
}

func metadataDimension(value interface{}) int {
	var n int
	switch v := value.(type) {
	case float64:
		n = int(v)
	case int:
		n = v
	case string:
		n, _ = strconv.Atoi(v)
	}
	if n < 1 || n > 10000 {
		return 0
	}
	return n
}

// A selection page has no SKU. Read the same public rows as the catalog, even
// for an empty selection, without resolving or changing individual orders.
func (s *source) pro100Selection(ctx context.Context) (publicpage.Page, error) {
	selection := publiccontent.Pro100()
	links := publiccontent.CatalogLinks(ctx)
	recharge := publiccontent.GPTRecharge().Resolve(links)
	page := publicpage.Page{
		Kind: "category", Path: selection.Path, Title: selection.Title,
		SEOTitle: selection.SEOTitle, SEODescription: selection.SEODescription,
		Summary: selection.Summary, Content: recharge.RewriteLinks(selection.Guide, links),
	}
	type choice struct {
		item  publicpage.Item
		price decimal.Decimal
	}
	var choices []choice
	positions := make(map[string]int)
	for number := 1; recharge.CategorySlug != ""; number++ {
		if err := ctx.Err(); err != nil {
			return publicpage.Page{}, err
		}
		rows, total, err := s.catalogProducts(ctx, "", number, 100)
		if err != nil {
			return publicpage.Page{}, err
		}
		for _, p := range rows {
			title := localized(p.Title)
			if p.Category.Slug != recharge.CategorySlug || p.FulfillmentType != "auto" ||
				p.Slug == "" || "/products/"+p.Slug == page.Path || !publiccontent.IsPro100Title(title) {
				continue
			}
			price, ok := pro100CardPrice(p)
			if !ok {
				continue
			}
			entry := choice{price: price.Decimal, item: publicpage.Item{
				Title: title, Path: "/products/" + url.PathEscape(p.Slug), Price: price.String(),
				Availability: "https://schema.org/InStock",
			}}
			if i, exists := positions[p.Slug]; exists {
				choices[i] = entry
			} else {
				positions[p.Slug] = len(choices)
				choices = append(choices, entry)
			}
		}
		if len(rows) == 0 || int64(number*100) >= total {
			break
		}
	}
	sort.SliceStable(choices, func(i, j int) bool { return choices[i].price.LessThan(choices[j].price) })
	for _, v := range choices {
		page.Items = append(page.Items, v.item)
	}
	if len(page.Items) == 0 {
		page.Content = "<p>" + html.EscapeString(selection.Empty) + "</p>" + page.Content
	}
	return page, nil
}

func pro100Stocked(status string, soldOut bool) bool {
	return !soldOut && (status == "in_stock" || status == "low_stock" || status == "unlimited")
}

// Match the storefront card's public quote. Never infer availability from a
// numeric count: the catalog may mask exact stock. This is display only.
func pro100CardPrice(p productpresenter.Product) (money.Amount, bool) {
	if p.PriceUnavailable || !pro100Stocked(p.StockStatus, p.IsSoldOut) {
		return money.Amount{}, false
	}
	quote := func(base money.Amount, effective, promotion *money.Amount) money.Amount {
		if effective != nil && effective.Decimal.LessThanOrEqual(base.Decimal) {
			return *effective
		}
		if promotion != nil && promotion.Decimal.LessThan(base.Decimal) {
			return *promotion
		}
		return base
	}
	price := quote(p.PriceAmount, p.EffectivePriceAmount, p.PromotionPriceAmount)
	if len(p.SKUs) == 0 {
		return price, !price.Decimal.IsNegative()
	}
	found := false
	for _, sku := range p.SKUs {
		if !sku.IsActive || sku.PriceUnavailable || !pro100Stocked(sku.StockStatus, sku.IsSoldOut) {
			continue
		}
		if len(p.SKUs) > 1 {
			amount := quote(sku.PriceAmount, sku.EffectivePriceAmount, sku.PromotionPriceAmount)
			if amount.Decimal.IsNegative() {
				continue
			}
			if !found || amount.Decimal.LessThan(price.Decimal) {
				price = amount
			}
		}
		found = true
	}
	return price, found && !price.Decimal.IsNegative()
}

const (
	feedHost     = "www.qzweb.cloud"
	feedOrigin   = "https://" + feedHost
	feedMaxItems = 500
	feedMaxBytes = 1_000_000
)

type feedCatalog interface {
	ListAnonymousProducts(context.Context, string, int, int) ([]productpresenter.Product, int64, error)
}

type feedSettings interface {
	GetSiteBrand() (settings.SiteBrand, error)
	GetSiteCurrency(string) (string, error)
}

// Only these five fields leave the anonymous catalog. Never serialize the product DTO.
type feedItem struct {
	ID     string      `json:"id"`
	Title  string      `json:"title"`
	Price  json.Number `json:"price"`
	Status string      `json:"status"`
	URL    string      `json:"url"`
}

type priceList struct {
	Format   string     `json:"format"`
	Name     string     `json:"name"`
	Currency string     `json:"currency"`
	Items    []feedItem `json:"items"`
}

func listedItem(p productpresenter.Product) (feedItem, bool) {
	title := strings.TrimSpace(localized(p.Title))
	slug := p.Slug
	if p.ID == 0 || title == "" || p.PriceUnavailable || slug == "" || slug == "." || slug == ".." ||
		slug != strings.TrimSpace(slug) || strings.ContainsAny(slug, "/\\?#%\r\n\x00") {
		return feedItem{}, false
	}
	price := p.PriceAmount
	if p.EffectivePriceAmount != nil {
		price = *p.EffectivePriceAmount
	}
	if !price.IsPositive() {
		return feedItem{}, false
	}
	status := p.StockStatus
	switch {
	case p.IsSoldOut:
		status = constants.ProductStockStatusOutOfStock
	case status == constants.ProductStockStatusUnlimited:
		status = constants.ProductStockStatusInStock
	case status == constants.ProductStockStatusInStock, status == constants.ProductStockStatusLowStock, status == constants.ProductStockStatusOutOfStock:
	default:
		return feedItem{}, false
	}
	return feedItem{
		ID: strconv.FormatUint(uint64(p.ID), 10), Title: title,
		Price: json.Number(price.StringFixed(2)), Status: status,
		URL: feedOrigin + "/products/" + url.PathEscape(slug),
	}, true
}

func buildPriceList(ctx context.Context, catalog feedCatalog, site feedSettings) ([]byte, error) {
	brand, err := site.GetSiteBrand()
	// The public storefront resolves legacy site_url settings at request time.
	// This feed is already bound to the main tenant and a fixed HTTPS origin.
	if err != nil || strings.TrimSpace(brand.SiteName) == "" {
		return nil, errors.New("missing storefront brand")
	}
	currency, err := site.GetSiteCurrency("CNY")
	if err != nil || currency != "CNY" {
		return nil, errors.New("expected CNY catalog")
	}
	list := priceList{Format: "bigejia.v1", Name: strings.TrimSpace(brand.SiteName), Currency: currency, Items: []feedItem{}}
	seen := make(map[uint]bool)
	const size = 100
	for page := 1; page <= feedMaxItems/size; page++ {
		rows, total, err := catalog.ListAnonymousProducts(ctx, "", page, size)
		if err != nil {
			return nil, err
		}
		for _, p := range rows {
			if seen[p.ID] || len(list.Items) == feedMaxItems {
				continue
			}
			if item, ok := listedItem(p); ok {
				seen[p.ID] = true
				list.Items = append(list.Items, item)
			}
		}
		if int64(page*size) >= total || len(rows) == 0 {
			break
		}
	}
	body, err := json.Marshal(list)
	if err != nil || len(body) > feedMaxBytes {
		return nil, errors.New("invalid or oversized bigejia feed")
	}
	return body, nil
}

// RegisterBigejia serves identical anonymous prices to every client. Coalesce
// refreshes so even simultaneous crawls cause one catalog read per 30 seconds.
func RegisterBigejia(routes gin.IRoutes, catalog feedCatalog, site feedSettings) {
	var mu sync.Mutex
	var expires time.Time
	var cached []byte
	read := func(ctx context.Context) []byte {
		mu.Lock()
		defer mu.Unlock()
		if time.Now().Before(expires) {
			return cached
		}
		data, err := buildPriceList(ctx, catalog, site)
		if err != nil {
			if ctx.Err() == nil {
				cached, expires = nil, time.Now().Add(5*time.Second)
			}
			return nil
		}
		cached, expires = data, time.Now().Add(30*time.Second)
		return data
	}
	serve := func(c *gin.Context) {
		c.Header("X-Robots-Tag", "noindex")
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Cache-Control", "no-store")
		ctx := c.Request.Context()
		host := strings.ToLower(c.Request.Host)
		if (host != feedHost && host != feedHost+":443") || !isMainSite(ctx) {
			c.Status(http.StatusNotFound)
			return
		}
		body := read(ctx)
		if body == nil {
			c.Header("Retry-After", "5")
			c.Status(http.StatusServiceUnavailable)
			return
		}
		c.Header("Content-Length", strconv.Itoa(len(body)))
		c.Header("Content-Type", "application/json; charset=utf-8")
		if c.Request.Method == http.MethodHead {
			c.Status(http.StatusOK)
			return
		}
		c.Data(http.StatusOK, "application/json; charset=utf-8", body)
	}
	routes.GET("/bigejia.json", serve)
	routes.HEAD("/bigejia.json", serve)
}
