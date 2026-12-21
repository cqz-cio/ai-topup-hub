package application

import (
	"context"
	"strings"
	"testing"
	"time"

	reseller "github.com/dujiao-next/internal/modules/reseller/contract"
	"github.com/dujiao-next/internal/modules/sitemap/contract"
)

type catalogStub struct {
	calls      int
	categories []contract.Category
	products   []contract.Product
}

func TestProductLastmodTracksContentUpdateUsingUTCAndCurrentSlug(t *testing.T) {
	catalog := &catalogStub{products: []contract.Product{{Slug: "ellaix-grok-plus-monthly", UpdatedAt: time.Date(2026, 11, 5, 0, 0, 0, 0, time.UTC)}}}
	service, err := NewService(catalog, &postStub{}, &cacheStub{})
	if err != nil {
		t.Fatal(err)
	}
	for _, updated := range []time.Time{catalog.products[0].UpdatedAt, time.Date(2026, 11, 15, 23, 15, 0, 0, time.FixedZone("CST", 8*3600))} {
		catalog.products[0].UpdatedAt = updated
		entries, err := service.collectURLs(context.Background(), "https://www.qzweb.cloud")
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, entry := range entries {
			if strings.HasSuffix(entry.Location, "/products/ellaix-grok-plus-monthly") {
				found = true
				if entry.LastModified != updated.UTC().Format("2006-01-02") {
					t.Fatal(entry)
				}
			}
		}
		if !found {
			t.Fatal("current product URL missing")
		}
	}
}

func (c *catalogStub) ListActiveCategories() ([]contract.Category, error) {
	c.calls++
	return c.categories, nil
}

func TestRechargeCategoryUsesCanonicalURLAndActualEditorialDate(t *testing.T) {
	catalog := &catalogStub{categories: []contract.Category{
		{ID: 1, Slug: "gpt-recharge", CreatedAt: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC)},
		{ID: 2, Slug: "other", CreatedAt: time.Date(2026, 10, 2, 0, 0, 0, 0, time.UTC)},
	}, products: []contract.Product{{CategoryID: 1, Slug: "plus"}, {CategoryID: 2, Slug: "other"}}}
	service, err := NewService(catalog, &postStub{}, &cacheStub{})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := service.collectURLs(context.Background(), "https://www.qzweb.cloud")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasSuffix(entry.Location, "/categories/gpt-recharge") && entry.LastModified != "2026-11-27" {
			t.Fatal(entry)
		}
		if strings.HasSuffix(entry.Location, "/categories/other") && entry.LastModified != "2026-10-02" {
			t.Fatal("unrelated category date changed")
		}
	}
}

func (c *catalogStub) ListActiveProducts(int) ([]contract.Product, error) {
	c.calls++
	return c.products, nil
}

type postStub struct {
	calls int
}

func (p *postStub) ListPublishedPosts(context.Context, int) ([]contract.PublishedPost, error) {
	p.calls++
	return nil, nil
}

type cacheStub struct {
	value    string
	setKey   string
	setValue string
	setTTL   time.Duration
}

func (c *cacheStub) GetString(context.Context, string) (string, error) {
	return c.value, nil
}

func (c *cacheStub) SetString(_ context.Context, key, value string, ttl time.Duration) error {
	c.setKey = key
	c.setValue = value
	c.setTTL = ttl
	return nil
}

func TestGenerateReturnsCachedDocumentWithoutReadingSources(t *testing.T) {
	catalog := &catalogStub{}
	posts := &postStub{}
	cache := &cacheStub{value: "<cached/>"}
	service, err := NewService(catalog, posts, cache)
	if err != nil {
		t.Fatalf("new service failed: %v", err)
	}

	got, err := service.Generate(context.Background(), "https://example.com/")
	if err != nil {
		t.Fatalf("generate failed: %v", err)
	}
	if got != "<cached/>" {
		t.Fatalf("cached document got %q", got)
	}
	if catalog.calls != 0 || posts.calls != 0 {
		t.Fatalf("cache hit must skip sources: catalog=%d posts=%d", catalog.calls, posts.calls)
	}
}

func TestGenerateCachesRenderedDocument(t *testing.T) {
	catalog := &catalogStub{}
	posts := &postStub{}
	cache := &cacheStub{}
	service, err := NewService(catalog, posts, cache)
	if err != nil {
		t.Fatalf("new service failed: %v", err)
	}

	document, err := service.Generate(context.Background(), "https://example.com/")
	if err != nil {
		t.Fatalf("generate failed: %v", err)
	}
	if cache.setKey != "sitemap:xml:https://example.com" {
		t.Fatalf("cache key got %q", cache.setKey)
	}
	if cache.setValue != document || cache.setValue == "" {
		t.Fatal("rendered document was not written to cache")
	}
	if cache.setTTL != 5*time.Minute {
		t.Fatalf("cache ttl got %s", cache.setTTL)
	}
	if catalog.calls != 2 || posts.calls != 1 {
		t.Fatalf("cache miss source calls: catalog=%d posts=%d", catalog.calls, posts.calls)
	}
}

func TestSitemapOmitsEmptyCategoriesWithoutScanningProductsTwice(t *testing.T) {
	catalog := &catalogStub{
		categories: []contract.Category{{ID: 1, Slug: "visible"}, {ID: 2, Slug: "empty"}, {ID: 3, Slug: "only-invalid-slug"}},
		products:   []contract.Product{{CategoryID: 1, Slug: "available"}, {CategoryID: 1, Slug: "sold-out"}, {CategoryID: 3, Slug: " "}},
	}
	service, err := NewService(catalog, &postStub{}, &cacheStub{})
	if err != nil {
		t.Fatal(err)
	}
	xml, err := service.Generate(context.Background(), "https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"/categories/visible", "/products/available", "/products/sold-out"} {
		if !strings.Contains(xml, want) {
			t.Fatal("missing visible URL", want)
		}
	}
	for _, forbidden := range []string{"/categories/empty", "/categories/only-invalid-slug", "/products/%20"} {
		if strings.Contains(xml, forbidden) {
			t.Fatal("included empty category or invalid URL", forbidden)
		}
	}
	if catalog.calls != 2 {
		t.Fatal("duplicate catalog scan", catalog.calls)
	}
}

func TestSitemapMatchesPublicRootCategoryExpansion(t *testing.T) {
	catalog := &catalogStub{
		categories: []contract.Category{{ID: 1, Slug: "parent"}, {ID: 2, ParentID: 1, Slug: "child"}, {ID: 3, Slug: "empty"}},
		products:   []contract.Product{{CategoryID: 2, Slug: "child-product"}},
	}
	service, err := NewService(catalog, &postStub{}, &cacheStub{})
	if err != nil {
		t.Fatal(err)
	}
	xml, err := service.Generate(context.Background(), "https://example.com")
	if err != nil || !strings.Contains(xml, "/categories/parent") || !strings.Contains(xml, "/categories/child") || strings.Contains(xml, "/categories/empty") {
		t.Fatal(xml, err)
	}
}

func TestV5StaticLastmodUsesContentDatesAndOmitsUnknown(t *testing.T) {
	date := func(day int) time.Time { return time.Date(2026, 10, day, 0, 0, 0, 0, time.UTC) }
	catalog := &catalogStub{products: []contract.Product{{Slug: "one", UpdatedAt: date(9)}, {Slug: "two", UpdatedAt: date(11)}}}
	posts := contract.PublishedPostReaderFunc(func(context.Context, int) ([]contract.PublishedPost, error) {
		blog, notice := date(12), date(13)
		return []contract.PublishedPost{{Slug: "blog", Type: "blog", PublishedAt: &blog}, {Slug: "notice", Type: "notice", PublishedAt: &notice}}, nil
	})
	s, _ := NewService(catalog, posts, &cacheStub{}, func(context.Context) (map[string]time.Time, error) {
		return map[string]time.Time{"/terms": date(14), "/privacy": date(15), "/about": date(16)}, nil
	})
	entries, err := s.collectURLs(context.Background(), "https://example.test")
	if err != nil {
		t.Fatal(err)
	}
	wanted := map[string]string{"/": "2026-10-11", "/products": "2026-10-11", "/blog": "2026-10-12", "/notice": "2026-10-13", "/terms": "2026-10-14", "/privacy": "2026-10-15", "/about": "2026-10-16"}
	for _, entry := range entries {
		for path, want := range wanted {
			if entry.Location == "https://example.test"+path && entry.LastModified != want {
				t.Fatal(entry, want)
			}
		}
	}
	empty, _ := NewService(&catalogStub{}, &postStub{}, &cacheStub{})
	entries, err = empty.collectURLs(context.Background(), "https://example.test")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.LastModified != "" {
			t.Fatal("invented current date", entry)
		}
	}
}

func TestPro100PermanentMainSitePath(t *testing.T) {
	for _, products := range [][]contract.Product{nil, {{Slug: "some-regional-sku"}}, {{Slug: "chatgpt-pro-100"}}} {
		service, _ := NewService(&catalogStub{products: products}, &postStub{}, &cacheStub{})
		body, err := service.Generate(context.Background(), "https://www.qzweb.cloud")
		if err != nil || strings.Count(body, "<loc>https://www.qzweb.cloud/products/chatgpt-pro-100</loc>") != 1 {
			t.Fatal(body, err)
		}
	}
	s, _ := NewService(&catalogStub{}, &postStub{}, &cacheStub{})
	ctx := reseller.WithTenantContext(context.Background(), reseller.ResellerTenantContext("example.test", 1, 2, ""))
	body, err := s.Generate(ctx, "https://example.test")
	if err != nil || strings.Contains(body, "/products/chatgpt-pro-100") {
		t.Fatal(body, err)
	}
}
