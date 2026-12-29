package publicpagewiring

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/dujiao-next/internal/constants"
	product "github.com/dujiao-next/internal/modules/catalog/product/transport/presenter"
	contentapp "github.com/dujiao-next/internal/modules/content/application"
	contentcontract "github.com/dujiao-next/internal/modules/content/contract"
	contentdomain "github.com/dujiao-next/internal/modules/content/domain"
	contenthttp "github.com/dujiao-next/internal/modules/content/transport/http"
	reseller "github.com/dujiao-next/internal/modules/reseller/contract"
	settings "github.com/dujiao-next/internal/modules/settings/application"
	"github.com/dujiao-next/internal/platform/http/publicpage"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

type siteSettings struct {
	values map[string]jsonmap.JSON
	err    error
}

func (s siteSettings) GetByKey(key string) (jsonmap.JSON, error) { return s.values[key], s.err }
func (s siteSettings) GetSiteCurrency(string) (string, error)    { return "CNY", s.err }

type postListFixture struct {
	query contentapp.PublicPostQuery
	fail  bool
}

func (p *postListFixture) ListPublic(_ context.Context, query contentapp.PublicPostQuery) ([]contentdomain.Post, int64, error) {
	p.query = query
	if p.fail {
		return nil, 0, errors.New("database offline")
	}
	return []contentdomain.Post{{Slug: "published", Type: "blog", TitleJSON: jsonmap.JSON{"zh-CN": "已发布文章"}, SummaryJSON: jsonmap.JSON{"zh-CN": "完整摘要"}}}, 13, nil
}
func (*postListFixture) GetPublicBySlug(context.Context, string) (*contentdomain.Post, error) {
	return nil, contentcontract.ErrNotFound
}
func (*postListFixture) ListRelatedProducts(context.Context, uint) ([]contentcontract.RelatedProduct, error) {
	return nil, nil
}

func TestHomeUsesLiveAnonymousPricesAndWhitelistedSiteConfig(t *testing.T) {
	f := fixture()
	settings := siteSettings{values: map[string]jsonmap.JSON{constants.SettingKeySiteConfig: {"brand": jsonmap.JSON{"site_name": "π星卡社", "site_url": "https://www.qzweb.cloud", "site_logo": "/brand/logo.png"}, "seo": jsonmap.JSON{"title": map[string]any{"zh-CN": "首页标题"}}, "private_key": "never expose"}}}
	s := source{products: f, catalog: f, settings: settings}
	page, err := s.Home(context.Background())
	if err != nil || len(page.Items) != 2 || page.Items[1].Price != "120.00" || f.categoryID != "" {
		t.Fatal(page, err)
	}
	if !strings.Contains(page.Content, "保存邮箱和查询密码") || page.SEOTitle != "首页标题" {
		t.Fatal("missing visible copy/metadata", page)
	}
	data, _ := s.publicConfig(context.Background(), false)
	if _, exists := data["private_key"]; exists {
		t.Fatal("private config escaped whitelist")
	}
	site, err := s.Site(context.Background())
	if err != nil || site.Name != "π星卡社" || site.Logo != "/brand/logo.png" {
		t.Fatal(site, err)
	}
	if site.ReturnPolicyPath != "/blog/purchase-and-agent-guide" {
		t.Fatal("main-store policy missing")
	}
	ctx := reseller.WithTenantContext(context.Background(), reseller.ResellerTenantContext("tenant.example", 3, 4, "tenant.example"))
	resellerSite, err := s.Site(ctx)
	if err != nil || resellerSite.ReturnPolicyPath != "" {
		t.Fatal("main-store policy crossed tenant boundary", resellerSite, err)
	}
	page, err = s.Home(ctx)
	if err != nil || strings.Contains(page.Content, "保存邮箱") || len(page.Links) != 0 {
		t.Fatal("main-home editorial content crossed tenant boundary")
	}
	f.err = errors.New("catalog unavailable")
	if _, err := s.Home(context.Background()); err == nil {
		t.Fatal("catalog failure became empty successful home")
	}
}

func TestBlogListSharesPublishedQueryPaginationAndErrorSemantics(t *testing.T) {
	f := &postListFixture{}
	s := source{posts: contenthttp.NewPublicHandler(f, nil, nil)}
	page, err := s.BlogList(context.Background(), 1, "")
	if err != nil || f.query.Type != "blog" || f.query.PageSize != 12 || len(page.Entries) != 1 || page.Pagination[0].Path != "/blog?page=2" {
		t.Fatal(page, f.query, err)
	}
	page, err = s.BlogList(context.Background(), 2, "")
	if err != nil || page.Path != "/blog?page=2" || page.Pagination[0].Path != "/blog" {
		t.Fatal(page, err)
	}
	if _, err := s.BlogList(context.Background(), 3, ""); !errors.Is(err, publicpage.ErrNotFound) {
		t.Fatal("out of range is not 404", err)
	}
	page, err = s.BlogList(context.Background(), 1, "Plus")
	if err != nil || !page.NoIndex || page.Path != "/blog" || f.query.Search != "Plus" {
		t.Fatal("search indexing", page, err)
	}
	f.fail = true
	if _, err := s.BlogList(context.Background(), 1, ""); err == nil || errors.Is(err, publicpage.ErrNotFound) {
		t.Fatal("database failure misclassified", err)
	}
}

func TestProductsAndLegalReadOnlyPublicContent(t *testing.T) {
	f := fixture()
	settings := siteSettings{values: map[string]jsonmap.JSON{constants.SettingKeySiteConfig: {
		"legal":   jsonmap.JSON{"terms": jsonmap.JSON{"zh-CN": "<h2>真实服务条款</h2>"}, "privacy": jsonmap.JSON{"en-US": "<p>Privacy policy</p>"}, "internal_notes": "secret"},
		"scripts": jsonmap.JSON{"private": "secret"},
	}}}
	s := source{products: f, catalog: f, settings: settings}
	page, err := s.Products(context.Background())
	if err != nil || page.Kind != "products" || page.Path != "/products" || len(page.Items) != 2 || page.Items[1].Price != "120.00" {
		t.Fatal(page, err)
	}
	page, err = s.Terms(context.Background())
	if err != nil || page.Content != "<h2>真实服务条款</h2>" || page.Kind != "legal" {
		t.Fatal(page, err)
	}
	page, err = s.Privacy(context.Background())
	if err != nil || page.Content != "<p>Privacy policy</p>" {
		t.Fatal(page, err)
	}
	config, err := s.publicConfig(context.Background(), false)
	if err != nil || config["scripts"] != nil || configMap(config["legal"])["internal_notes"] != nil {
		t.Fatal("private data escaped whitelist", config, err)
	}
	settings.values[constants.SettingKeySiteConfig]["legal"] = nil
	if _, err = s.Terms(context.Background()); !errors.Is(err, publicpage.ErrNotFound) {
		t.Fatal("empty policy must not return success", err)
	}
}

func TestNoticeListUsesPublishedNoticeQueryAndOwnPagination(t *testing.T) {
	f := &postListFixture{}
	s := source{posts: contenthttp.NewPublicHandler(f, nil, nil)}
	page, err := s.NoticeList(context.Background(), 1, "")
	if err != nil || f.query.Type != "notice" || page.Kind != "notice-list" || page.Pagination[0].Path != "/notice?page=2" || page.Entries[0].Path != "/blog/published" {
		t.Fatal(page, f.query, err)
	}
	page, err = s.NoticeList(context.Background(), 2, "售后")
	if err != nil || !page.NoIndex || page.Path != "/notice" || f.query.Search != "售后" {
		t.Fatal(page, err)
	}
	if _, err = s.NoticeList(context.Background(), 3, ""); !errors.Is(err, publicpage.ErrNotFound) {
		t.Fatal(err)
	}
}

type feedFixture struct {
	rows     []product.Product
	count    int
	failAt   int
	currency string
}

func (f *feedFixture) GetSiteBrand() (settings.SiteBrand, error) {
	// A legacy configured URL must neither disable the feed nor leak into links.
	return settings.SiteBrand{SiteName: "π星卡社", SiteURL: "http://legacy.invalid/"}, nil
}
func (f *feedFixture) GetSiteCurrency(fallback string) (string, error) {
	if f.currency != "" {
		return f.currency, nil
	}
	return fallback, nil
}
func (f *feedFixture) ListAnonymousProducts(_ context.Context, category string, page, size int) ([]product.Product, int64, error) {
	f.count++
	if category != "" || page == f.failAt {
		return nil, 0, errors.New("private error")
	}
	return f.rows[(page-1)*size : min(page*size, len(f.rows))], int64(len(f.rows)), nil
}

func feedProduct() product.Product {
	effective := money.FromDecimal(decimal.NewFromInt(105))
	return product.Product{ID: 125, Slug: "plus-sku", Title: jsonmap.JSON{"zh-CN": "月卡", "en-US": "Monthly"},
		PriceAmount: money.FromDecimal(decimal.NewFromInt(115)), EffectivePriceAmount: &effective, StockStatus: "in_stock",
		ManualStockAvailable: 456, Content: jsonmap.JSON{"zh-CN": "private note"}}
}

func feedEngine(f *feedFixture) *gin.Engine {
	r := gin.New()
	RegisterBigejia(r, f, f)
	return r
}

func feedRequest(r http.Handler, method, host string, tenant reseller.TenantContext) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "https://"+host+"/bigejia.json?page=3&user_id=7", nil)
	req.Header.Set("Authorization", "Bearer fixture")
	req.Header.Set("Cookie", "theme=fixture")
	req.Header.Set("X-Forwarded-Host", "foreign.invalid")
	req = req.WithContext(reseller.WithTenantContext(req.Context(), tenant))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func TestBigejiaPublicResponse(t *testing.T) {
	main := reseller.MainTenantContext(feedHost)
	f := &feedFixture{rows: []product.Product{feedProduct()}}
	r := feedEngine(f)
	res := feedRequest(r, "GET", feedHost, main)
	expected := `{"format":"bigejia.v1","name":"π星卡社","currency":"CNY","items":[{"id":"125","title":"月卡","price":105.00,"status":"in_stock","url":"https://www.qzweb.cloud/products/plus-sku"}]}`
	if res.Code != 200 || res.Body.String() != expected || res.Header().Get("Content-Type") != "application/json; charset=utf-8" || res.Header().Get("X-Robots-Tag") != "noindex" || res.Header().Get("Set-Cookie") != "" {
		t.Fatalf("unexpected response %v %s", res.Header(), res.Body)
	}
	head := feedRequest(r, "HEAD", feedHost, main)
	if head.Code != 200 || head.Body.Len() != 0 || head.Header().Get("Content-Length") != strconv.Itoa(len(expected)) || f.count != 1 {
		t.Fatal("HEAD or cache mismatch")
	}
	if feedRequest(r, "GET", "foreign.invalid", main).Code != 404 ||
		feedRequest(r, "GET", feedHost, reseller.ResellerTenantContext(feedHost, 1, 2, feedHost)).Code != 404 ||
		feedRequest(r, "POST", feedHost, main).Code == 200 {
		t.Fatal("unexpected access")
	}
}

func TestBigejiaItems(t *testing.T) {
	p := feedProduct()
	p.EffectivePriceAmount = nil
	p.Title = jsonmap.JSON{"en-US": "Monthly"}
	p.PriceAmount = money.FromDecimal(decimal.RequireFromString("39.84"))
	p.Slug = "套装 1"
	for from, want := range map[string]string{"in_stock": "in_stock", "low_stock": "low_stock", "out_of_stock": "out_of_stock", "unlimited": "in_stock"} {
		p.StockStatus = from
		got, ok := listedItem(p)
		if !ok || got.Status != want || got.Price != "39.84" || got.Title != "Monthly" || got.URL != feedOrigin+"/products/%E5%A5%97%E8%A3%85%201" {
			t.Fatal(got)
		}
	}
	p.IsSoldOut = true
	p.StockStatus = "unlimited"
	if v, _ := listedItem(p); v.Status != "out_of_stock" {
		t.Fatal(v)
	}
	for _, slug := range []string{"", ".", "..", "../account", "//foreign.invalid", "%2fadmin", "z?x=1", "x#y", "x\\y"} {
		p.Slug = slug
		if _, ok := listedItem(p); ok {
			t.Fatal(slug)
		}
	}
	p = feedProduct()
	p.PriceUnavailable = true
	if _, ok := listedItem(p); ok {
		t.Fatal("unavailable price")
	}
	p = feedProduct()
	p.EffectivePriceAmount = &money.Amount{}
	if _, ok := listedItem(p); ok {
		t.Fatal("zero price")
	}
}

func TestBigejiaBoundsAndErrors(t *testing.T) {
	f := &feedFixture{}
	for i := 1; i <= 520; i++ {
		p := feedProduct()
		p.ID = uint(i)
		p.Slug = fmt.Sprintf("p-%d", i)
		f.rows = append(f.rows, p)
	}
	body, err := buildPriceList(t.Context(), f, f)
	var parsed priceList
	if err != nil || json.Unmarshal(body, &parsed) != nil || len(parsed.Items) != 500 || f.count != 5 || len(body) > feedMaxBytes {
		t.Fatal(err, len(parsed.Items), f.count)
	}
	f.failAt = 2
	f.count = 0
	r := feedEngine(f)
	fail := feedRequest(r, "GET", feedHost, reseller.MainTenantContext(feedHost))
	if fail.Code != 503 || fail.Header().Get("Retry-After") == "" || fail.Body.Len() != 0 {
		t.Fatal("partial or private error response")
	}
	f.failAt = 0
	f.currency = "USD"
	if _, err := buildPriceList(t.Context(), f, f); err == nil {
		t.Fatal("wrong currency")
	}
	f.currency = "CNY"
	f.rows[0].Title = jsonmap.JSON{"zh-CN": strings.Repeat("x", feedMaxBytes)}
	if _, err := buildPriceList(t.Context(), f, f); err == nil {
		t.Fatal("oversized feed")
	}
	f.rows = nil
	body, err = buildPriceList(t.Context(), f, f)
	if err != nil || !strings.Contains(string(body), `"items":[]`) {
		t.Fatal("invalid empty catalog")
	}
}

func TestBigejiaCacheRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &feedFixture{rows: []product.Product{feedProduct()}}
		r := feedEngine(f)
		main := reseller.MainTenantContext(feedHost)
		var wg sync.WaitGroup
		for range 12 {
			wg.Go(func() {
				if feedRequest(r, "GET", feedHost, main).Code != 200 {
					t.Error("parallel fetch")
				}
			})
		}
		wg.Wait()
		if f.count != 1 {
			t.Fatal(f.count)
		}
		f.rows[0].IsSoldOut = true
		time.Sleep(31 * time.Second)
		if !strings.Contains(feedRequest(r, "GET", feedHost, main).Body.String(), "out_of_stock") || f.count != 2 {
			t.Fatal("stale stock")
		}
	})
}
