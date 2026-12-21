package application

import (
	"context"
	reseller "github.com/dujiao-next/internal/modules/reseller/contract"
	"github.com/dujiao-next/internal/modules/sitemap/contract"
	"strings"
	"testing"
)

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
