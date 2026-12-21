package publicpagewiring

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	categorydomain "github.com/dujiao-next/internal/modules/catalog/category/domain"
	productcontract "github.com/dujiao-next/internal/modules/catalog/product/contract"
	productpresenter "github.com/dujiao-next/internal/modules/catalog/product/transport/presenter"
	reseller "github.com/dujiao-next/internal/modules/reseller/contract"
	"github.com/dujiao-next/internal/platform/http/publicpage"
	"github.com/dujiao-next/internal/platform/publiccontent"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

type categoryFixture struct {
	categories []categorydomain.Category
	rows       []string
	items      map[string]productpresenter.Product
	err        error
	tenant     reseller.TenantContext
	categoryID string
}

type batchCategoryFixture struct {
	*categoryFixture
	calls int
}

func (f *batchCategoryFixture) ListAnonymousProducts(_ context.Context, _ string, _, _ int) ([]productpresenter.Product, int64, error) {
	f.calls++
	return []productpresenter.Product{f.items["pro"], f.items["plus"]}, 2, nil
}

type unexpectedDetailReader struct{}

type grokCatalogFixture struct {
	rows  []productpresenter.Product
	calls int
}

func (f *grokCatalogFixture) ReadAnonymousProduct(_ context.Context, slug string) (productpresenter.Product, error) {
	for _, p := range f.rows {
		if p.Slug == slug {
			return p, nil
		}
	}
	return productpresenter.Product{}, productcontract.ErrNotFound
}
func (f *grokCatalogFixture) ListAnonymousProductSlugs(context.Context, string, int, int) ([]string, int64, error) {
	panic("unexpected per-product reads")
}
func (f *grokCatalogFixture) ListAnonymousProducts(_ context.Context, category string, _, _ int) ([]productpresenter.Product, int64, error) {
	if category != "23" {
		panic("wrong category")
	}
	f.calls++
	return f.rows, int64(len(f.rows)), nil
}
func TestGrokAlternativesUseSevenCurrentPublicURLsAndOneBatch(t *testing.T) {
	f := &grokCatalogFixture{}
	for i, tier := range []string{"plus", "premium", "super", "ultra"} {
		for j, period := range []string{"monthly", "yearly"} {
			f.rows = append(f.rows, productpresenter.Product{ID: uint(66 + i*2 + j), Slug: "ellaix-grok-" + tier + "-" + period, Title: jsonmap.JSON{"zh-CN": tier + period}, PriceAmount: money.FromDecimal(decimal.NewFromInt(88)), IsSoldOut: i == 0 && j == 0})
		}
	}
	for i := range f.rows {
		f.rows[i].Category.ID = 23
	}
	// Alias identification survives a future rename; only the canonical URL is emitted.
	f.rows[7].SlugAliases = []string{f.rows[7].Slug}
	f.rows[7].Slug = "ultra-year-current"
	s := source{products: f, catalog: f}
	for _, current := range f.rows {
		before := f.calls
		page, err := s.Product(context.Background(), current.Slug)
		if err != nil || len(page.RelatedProducts) != 7 || f.calls != before+1 {
			t.Fatal(page, err, f.calls)
		}
		for _, peer := range page.RelatedProducts {
			if peer.Path == page.Path || peer.Path == "/products/ellaix-grok-ultra-yearly" || peer.Price != "88.00" {
				t.Fatal(peer)
			}
		}
	}
}

func (unexpectedDetailReader) ReadAnonymousProduct(context.Context, string) (productpresenter.Product, error) {
	panic("N+1 detail lookup in batched catalog")
}

func TestCatalogUsesBatchProjectionInsteadOfPerProductReads(t *testing.T) {
	f := &batchCategoryFixture{categoryFixture: fixture()}
	page, err := (&source{catalog: f, products: unexpectedDetailReader{}}).Products(context.Background())
	if err != nil || f.calls != 1 || len(page.Items) != 2 || page.Items[1].Price != "120.00" {
		t.Fatal(page, f.calls, err)
	}
}

func (f *categoryFixture) ListActive() ([]categorydomain.Category, error) { return f.categories, f.err }
func (f *categoryFixture) ListAnonymousProductSlugs(ctx context.Context, category string, page, size int) ([]string, int64, error) {
	f.tenant, _ = reseller.TenantFromContext(ctx)
	f.categoryID = category
	return f.rows, int64(len(f.rows)), f.err
}
func (f *categoryFixture) ReadAnonymousProduct(_ context.Context, slug string) (productpresenter.Product, error) {
	if f.err != nil {
		return productpresenter.Product{}, f.err
	}
	if p, ok := f.items[slug]; ok {
		return p, nil
	}
	return productpresenter.Product{}, productcontract.ErrNotFound
}
func fixture() *categoryFixture {
	discount := money.FromDecimal(decimal.NewFromInt(120))
	return &categoryFixture{
		categories: []categorydomain.Category{{ID: 9, Slug: "gpt-recharge", NameJSON: jsonmap.JSON{"zh-CN": "GPT（卡冲）"}}},
		rows:       []string{"pro", "hidden", "plus"},
		items: map[string]productpresenter.Product{
			"pro":  {Slug: "pro", Title: jsonmap.JSON{"zh-CN": "Pro"}, PriceAmount: money.FromDecimal(decimal.NewFromInt(700)), IsSoldOut: true},
			"plus": {Slug: "plus", Title: jsonmap.JSON{"zh-CN": "Plus"}, PriceAmount: money.FromDecimal(decimal.NewFromInt(130)), EffectivePriceAmount: &discount},
		},
	}
}
func TestCategoryUsesVisibleLiveAnonymousProductsAndCurrentPrices(t *testing.T) {
	f := fixture()
	s := source{categories: f, catalog: f, products: f}
	ctx := publiccontent.WithCatalogLinks(context.Background(), map[string]string{"/categories/gpt-recharge": "/categories/gpt-recharge"})
	page, err := s.Category(ctx, "gpt-recharge")
	if err != nil {
		t.Fatal(err)
	}
	if f.categoryID != "9" || len(page.Items) != 2 || page.Items[0].Path != "/products/plus" || page.Items[0].Price != "120.00" || page.Items[1].Availability != "https://schema.org/OutOfStock" {
		t.Fatalf("unexpected projection: %+v", page)
	}
	if !strings.Contains(page.Content, "/blog/chatgpt-plus-code-guide") || page.SEOTitle == "" {
		t.Fatal("guide missing")
	}
	item := f.items["plus"]
	item.EffectivePriceAmount = nil
	item.PriceAmount = money.FromDecimal(decimal.NewFromInt(140))
	f.items["plus"] = item
	updated, _ := s.Category(context.Background(), "gpt-recharge")
	if updated.Items[0].Price != "140.00" {
		t.Fatal("stale price")
	}
}
func TestCategoryRejectsMissingEmptyAndFailedCatalogs(t *testing.T) {
	for _, testCase := range []string{"missing", "empty", "failed"} {
		t.Run(testCase, func(t *testing.T) {
			f := fixture()
			if testCase == "missing" {
				f.categories = nil
			}
			if testCase == "empty" {
				f.rows = nil
			}
			if testCase == "failed" {
				f.err = errors.New("database failure")
			}
			_, err := (&source{categories: f, catalog: f, products: f}).Category(context.Background(), "gpt-recharge")
			if err == nil {
				t.Fatal("unexpected success")
			}
			if testCase != "failed" && !errors.Is(err, publicpage.ErrNotFound) {
				t.Fatal(err)
			}
		})
	}
}
func TestCategoryDoesNotExportMainStoreCopyToReseller(t *testing.T) {
	f := fixture()
	ctx := reseller.WithTenantContext(context.Background(), reseller.ResellerTenantContext("tenant.example", 3, 4, "tenant.example"))
	page, err := (&source{categories: f, catalog: f, products: f}).Category(ctx, "gpt-recharge")
	if err != nil {
		t.Fatal(err)
	}
	if page.Content != "" || page.Title != "GPT（卡冲）" || !f.tenant.IsReseller() {
		t.Fatal("main-site copy crossed tenant boundary")
	}
}

type selectionSource struct{ *source }

func (s selectionSource) Site(ctx context.Context) (publicpage.Site, error) {
	return publicpage.Site{Name: "π星卡社", URL: "https://www.qzweb.cloud", Currency: "CNY", CatalogLinks: publiccontent.CatalogLinks(ctx)}, nil
}

func selectionFixture(f *categoryFixture) selectionSource {
	return selectionSource{&source{categories: f, catalog: f, products: f, catalogLinks: func(context.Context, map[string]string) (map[string]string, error) {
		return map[string]string{"/categories/gpt-recharge": "/categories/gpt-recharge"}, nil
	}}}
}

func pro100Row(slug, title string, price int64) productpresenter.Product {
	p := productpresenter.Product{Slug: slug, Title: jsonmap.JSON{"zh-CN": title}, FulfillmentType: "auto", PriceAmount: money.FromDecimal(decimal.NewFromInt(price)), StockStatus: "in_stock"}
	p.Category.Slug = "gpt-recharge"
	return p
}

func TestPro100Selection(t *testing.T) {
	f := fixture()
	f.rows = []string{"a", "b", "c", "hidden"}
	a := pro100Row("a", "ChatGPT Pro 100美金 兑换码｜菲区｜自动发码", 700)
	b := pro100Row("b", "ChatGPT Pro 100美金 兑换码｜瑞典｜自动发码", 680)
	c := pro100Row("c", "ChatGPT Pro 100 美元（iOS 美区）", 800)
	c.EffectivePriceAmount = &b.PriceAmount
	f.items = map[string]productpresenter.Product{"a": a, "b": b, "c": c}
	s := selectionFixture(f)
	r := gin.New()
	publicpage.New(s).Register(r, nil)
	request := func(method, path string, code int) string {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, "https://www.qzweb.cloud"+path, nil))
		if w.Code != code {
			t.Fatalf("got status %d for %s", w.Code, path)
		}
		return w.Body.String()
	}
	path := publiccontent.Pro100().Path
	body := request("GET", path, 200)
	for _, part := range []string{"<h1>" + publiccontent.Pro100().Title + "</h1>", "https://www.qzweb.cloud" + path, "CollectionPage", "ItemList", "680.00", "700.00"} {
		if !strings.Contains(body, part) {
			t.Errorf("missing %q", part)
		}
	}
	if strings.Contains(body, "/products/hidden") {
		t.Error("hidden product")
	}
	if strings.Contains(body, `"@type":"Product"`) || strings.Contains(body, `"@type":"Offer"`) {
		t.Error("selection presented as a SKU")
	}
	if request("HEAD", path, 200) != "" {
		t.Error("HEAD has a body")
	}
	request("GET", path+"/", 301)
	ctx, _ := s.PrepareContext(context.Background())
	check := func(want string) {
		t.Helper()
		page, err := s.Product(ctx, "chatgpt-pro-100")
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, item := range page.Items {
			got = append(got, strings.TrimPrefix(item.Path, "/products/"))
		}
		if strings.Join(got, ",") != want {
			t.Errorf("got %v, expected %s", got, want)
		}
	}
	check("b,c,a")
	f.rows = []string{"a", "c"}
	check("c,a")
	a.PriceAmount = money.FromDecimal(decimal.NewFromInt(619))
	f.items["a"] = a
	check("a,c")
	f.rows = nil
	check("")
	empty := request("GET", path, 200)
	if !strings.Contains(empty, publiccontent.Pro100().Empty) || !strings.Contains(empty, "/blog/chatgpt-code-region-check") || strings.Contains(empty, `href="/products/a"`) {
		t.Fatal("invalid empty selection")
	}
	f.rows = []string{"b"}
	check("b")
	tenant := reseller.WithTenantContext(ctx, reseller.ResellerTenantContext("example.test", 1, 2, ""))
	if _, err := s.Product(tenant, "chatgpt-pro-100"); !errors.Is(err, publicpage.ErrNotFound) {
		t.Fatal("selection leaked into reseller")
	}
	f.err = errors.New("unavailable")
	if _, err := s.Product(ctx, "chatgpt-pro-100"); err == nil {
		t.Fatal("failed catalog must not look empty")
	}
}

func TestPro100Filters(t *testing.T) {
	f := fixture()
	f.rows = nil
	add := func(p productpresenter.Product) { f.rows = append(f.rows, p.Slug); f.items[p.Slug] = p }
	for _, name := range []string{"ChatGPT Plus 100美元", "ChatGPT Pro 1000 美元", "ChatGPT Pro 200 美金", "ChatGPT Pro 100美金成品号", "ChatGPT Pro 100美元续费", "ChatGPT Pro 100/500"} {
		add(pro100Row(name, name, 100))
	}
	for key, mutate := range map[string]func(*productpresenter.Product){
		"sold":        func(p *productpresenter.Product) { p.IsSoldOut = true },
		"unavailable": func(p *productpresenter.Product) { p.PriceUnavailable = true },
		"unknown":     func(p *productpresenter.Product) { p.StockStatus = "unknown" },
		"manual":      func(p *productpresenter.Product) { p.FulfillmentType = "manual" },
		"other":       func(p *productpresenter.Product) { p.Category.Slug = "elsewhere" },
		"inactive":    func(p *productpresenter.Product) { p.SKUs = []productpresenter.SKU{{StockStatus: "in_stock"}} },
	} {
		p := pro100Row(key, "ChatGPT Pro 100美金｜瑞典", 600)
		mutate(&p)
		add(p)
	}
	multi := pro100Row("future", "GPT Pro 100 USD｜新地区", 799)
	for _, i := range []int64{100, 200, 300, 700, 650} {
		multi.SKUs = append(multi.SKUs, productpresenter.SKU{PriceAmount: money.FromDecimal(decimal.NewFromInt(i)), IsActive: i != 100, IsSoldOut: i == 200, PriceUnavailable: i == 300, StockStatus: "low_stock"})
	}
	add(multi)
	s := selectionFixture(f)
	ctx, _ := s.PrepareContext(context.Background())
	p, err := s.Product(ctx, "chatgpt-pro-100")
	if err != nil || len(p.Items) != 1 || p.Items[0].Price != "650.00" || p.Items[0].Path != "/products/future" {
		t.Fatal(p.Items, err)
	}
}
