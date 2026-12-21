package publicpagewiring

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	productpresenter "github.com/dujiao-next/internal/modules/catalog/product/transport/presenter"
	reseller "github.com/dujiao-next/internal/modules/reseller/contract"
	"github.com/dujiao-next/internal/platform/http/publicpage"
	"github.com/dujiao-next/internal/platform/publiccontent"
	"github.com/dujiao-next/internal/shared/jsonmap"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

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
