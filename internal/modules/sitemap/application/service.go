package application

import (
	"context"
	"encoding/xml"
	"fmt"
	"net/url"
	"strings"
	"time"

	reseller "github.com/dujiao-next/internal/modules/reseller/contract"
	"github.com/dujiao-next/internal/modules/sitemap/contract"
	"github.com/dujiao-next/internal/modules/sitemap/domain"
	"github.com/dujiao-next/internal/platform/publiccontent"
)

// Service 生成 sitemap.xml / robots.txt 内容。
type Service struct {
	catalog     contract.CatalogReader
	posts       contract.PublishedPostReader
	cache       contract.Cache
	staticDates contract.StaticDateReader
}

// NewService 创建 sitemap 服务。
func NewService(
	catalog contract.CatalogReader,
	posts contract.PublishedPostReader,
	cacheStore contract.Cache,
	staticDates ...contract.StaticDateReader,
) (*Service, error) {
	if catalog == nil || posts == nil || cacheStore == nil {
		return nil, fmt.Errorf("sitemap: required dependency is nil")
	}
	service := &Service{
		catalog: catalog,
		posts:   posts,
		cache:   cacheStore,
	}
	if len(staticDates) > 0 {
		service.staticDates = staticDates[0]
	}
	return service, nil
}

const (
	sitemapCacheTTL    = 5 * time.Minute
	sitemapCachePrefix = "sitemap:xml:"
	sitemapMaxFetch    = 50000 // 单次拉取上限，避免极端数据量打爆内存
)

// Generate 生成 sitemap.xml 内容；baseURL 必须是不带尾斜杠的站点根（如 https://example.com）
func (s *Service) Generate(ctx context.Context, baseURL string) (string, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		return "", fmt.Errorf("sitemap: empty base url")
	}

	cacheKey := sitemapCachePrefix + baseURL
	if cached, err := s.cache.GetString(ctx, cacheKey); err == nil && cached != "" {
		return cached, nil
	}

	entries, err := s.collectURLs(ctx, baseURL)
	if err != nil {
		return "", err
	}

	xmlStr, err := renderSitemapXML(entries)
	if err != nil {
		return "", err
	}

	_ = s.cache.SetString(ctx, cacheKey, xmlStr, sitemapCacheTTL)
	return xmlStr, nil
}

// GenerateRobots 生成 robots.txt 内容
func (s *Service) GenerateRobots(baseURL string) string {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	var b strings.Builder
	b.WriteString("User-agent: *\n")
	b.WriteString("Disallow: /api/\n")
	// The storefront renders its content from these anonymous read endpoints.
	// Keep private APIs blocked while allowing search engines to render pages.
	for _, path := range []string{"config", "products", "categories", "posts", "post-categories", "banners", "member-levels"} {
		b.WriteString("Allow: /api/v1/public/" + path + "$\n")
		b.WriteString("Allow: /api/v1/public/" + path + "?\n")
	}
	b.WriteString("Allow: /api/v1/public/products/\n")
	b.WriteString("Allow: /api/v1/public/posts/\n")
	b.WriteString("Disallow: /admin/\n")
	b.WriteString("Disallow: /me/\n")
	b.WriteString("Disallow: /cart\n")
	// Let crawlers read the public cart shell's noindex header, including its
	// query/trailing-slash variants. Keep /cart/* and other /cart prefixes blocked.
	for _, path := range []string{"/cart$", "/cart?", "/cart/$", "/cart/?"} {
		b.WriteString("Allow: " + path + "\n")
	}
	b.WriteString("Disallow: /checkout\n")
	b.WriteString("Disallow: /pay\n")
	b.WriteString("Disallow: /orders/\n")
	b.WriteString("Disallow: /recharge-orders/\n")
	b.WriteString("Disallow: /guest/\n")
	b.WriteString("Disallow: /auth/\n")
	if baseURL != "" {
		b.WriteString("\n")
		b.WriteString("Sitemap: ")
		b.WriteString(baseURL)
		b.WriteString("/sitemap.xml\n")
	}
	return b.String()
}

// xmlEntry 是 sitemap.xml 的传输结构。
type xmlEntry struct {
	XMLName    xml.Name `xml:"url"`
	Loc        string   `xml:"loc"`
	LastMod    string   `xml:"lastmod,omitempty"`
	ChangeFreq string   `xml:"changefreq,omitempty"`
	Priority   string   `xml:"priority,omitempty"`
}

type urlSet struct {
	XMLName xml.Name   `xml:"urlset"`
	Xmlns   string     `xml:"xmlns,attr"`
	URLs    []xmlEntry `xml:"url"`
}

func (s *Service) collectURLs(ctx context.Context, baseURL string) ([]domain.URL, error) {
	entries := make([]domain.URL, 0, 64)
	staticDates := map[string]time.Time{}
	if s.staticDates != nil {
		dates, err := s.staticDates(ctx)
		if err != nil {
			return nil, fmt.Errorf("sitemap: read content dates: %w", err)
		}
		for path, date := range dates {
			staticDates[path] = date
		}
	}

	// 1. 静态页面
	staticPages := []struct {
		Path       string
		ChangeFreq string
		Priority   string
	}{
		{"/", "daily", "1.0"},
		{"/products", "daily", "0.9"},
		{"/blog", "weekly", "0.6"},
		{"/notice", "weekly", "0.5"},
		{"/about", "monthly", "0.3"},
		{"/terms", "yearly", "0.2"},
		{"/privacy", "yearly", "0.2"},
	}
	tenant, hasTenant := reseller.TenantFromContext(ctx)
	mainStore := !hasTenant || (tenant.IsMain && !tenant.Unavailable)
	selection := publiccontent.Pro100().Path
	if mainStore {
		// The guide remains useful when no region is available. No synthetic lastmod.
		entries = append(entries, domain.URL{Location: baseURL + selection, ChangeFrequency: "daily", Priority: "0.8"})
	}
	for _, p := range staticPages {
		entries = append(entries, domain.URL{
			Location:     baseURL + p.Path,
			LastModified: dateOnly(staticDates[p.Path]),
			// Unknown content modification time: omit rather than emit today's date.
			ChangeFrequency: p.ChangeFreq,
			Priority:        p.Priority,
		})
	}

	// Read the visible product set once; empty categories have no public document.
	products, err := s.catalog.ListActiveProducts(sitemapMaxFetch)
	if err != nil {
		return nil, fmt.Errorf("sitemap: list products: %w", err)
	}
	populated := make(map[uint]bool)
	var catalogDate time.Time
	for _, product := range products {
		if strings.TrimSpace(product.Slug) != "" {
			populated[product.CategoryID] = true
			if product.UpdatedAt.After(catalogDate) {
				catalogDate = product.UpdatedAt
			}
		}
	}
	for i := range entries {
		if entries[i].Location == baseURL+"/" || entries[i].Location == baseURL+"/products" {
			entries[i].LastModified = dateOnly(catalogDate)
		}
	}
	// 2. 启用且有公开商品的分类
	categories, err := s.catalog.ListActiveCategories()
	if err != nil {
		return nil, fmt.Errorf("sitemap: list categories: %w", err)
	}
	// The public catalog includes active immediate children of a root category.
	// Use a separate set so category ordering cannot accidentally include deeper descendants.
	withChildren := make(map[uint]bool)
	for _, cat := range categories {
		if cat.ParentID != 0 && populated[cat.ID] {
			withChildren[cat.ParentID] = true
		}
	}
	for _, cat := range categories {
		if (!populated[cat.ID] && !(cat.ParentID == 0 && withChildren[cat.ID])) || strings.TrimSpace(cat.Slug) == "" {
			continue
		}
		lastModified := cat.CreatedAt.UTC().Format("2006-01-02")
		guide := publiccontent.GPTRecharge()
		if cat.Slug == guide.CategorySlug && lastModified < guide.UpdatedAt {
			lastModified = guide.UpdatedAt
		}
		entries = append(entries, domain.URL{
			Location:        baseURL + "/categories/" + url.PathEscape(cat.Slug),
			LastModified:    lastModified,
			ChangeFrequency: "weekly",
			Priority:        "0.7",
		})
	}

	// 3. 上架的商品（OnlyActive 已含分类启用过滤）
	for _, p := range products {
		if strings.TrimSpace(p.Slug) == "" || (mainStore && "/products/"+p.Slug == selection) {
			continue
		}
		entries = append(entries, domain.URL{
			Location:        baseURL + "/products/" + url.PathEscape(p.Slug),
			LastModified:    p.UpdatedAt.UTC().Format("2006-01-02"),
			ChangeFrequency: "daily",
			Priority:        "0.8",
		})
	}

	// 4. 已发布的博客 / 公告
	posts, err := s.posts.ListPublishedPosts(ctx, sitemapMaxFetch)
	if err != nil {
		return nil, fmt.Errorf("sitemap: list posts: %w", err)
	}
	listDates := map[string]time.Time{}
	for _, post := range posts {
		if strings.TrimSpace(post.Slug) == "" {
			continue
		}
		lastmod := post.CreatedAt
		if post.PublishedAt != nil {
			lastmod = *post.PublishedAt
		}
		listPath := "/blog"
		if post.Type == "notice" {
			listPath = "/notice"
		}
		if lastmod.After(listDates[listPath]) {
			listDates[listPath] = lastmod
		}
		// blog 与 notice 共用 /blog/:slug 详情页（user 前台 Notice.vue 跳转到 /blog/{slug}）
		entries = append(entries, domain.URL{
			Location:        baseURL + "/blog/" + url.PathEscape(post.Slug),
			LastModified:    dateOnly(lastmod),
			ChangeFrequency: "monthly",
			Priority:        "0.5",
		})
	}
	for i := range entries {
		for path, date := range listDates {
			if entries[i].Location == baseURL+path {
				entries[i].LastModified = dateOnly(date)
			}
		}
	}

	return entries, nil
}

func dateOnly(date time.Time) string {
	if date.IsZero() {
		return ""
	}
	return date.UTC().Format("2006-01-02")
}

func renderSitemapXML(entries []domain.URL) (string, error) {
	xmlEntries := make([]xmlEntry, 0, len(entries))
	for _, entry := range entries {
		xmlEntries = append(xmlEntries, xmlEntry{
			Loc:        entry.Location,
			LastMod:    entry.LastModified,
			ChangeFreq: entry.ChangeFrequency,
			Priority:   entry.Priority,
		})
	}
	set := urlSet{
		Xmlns: "http://www.sitemaps.org/schemas/sitemap/0.9",
		URLs:  xmlEntries,
	}
	body, err := xml.MarshalIndent(set, "", "  ")
	if err != nil {
		return "", err
	}
	return xml.Header + string(body) + "\n", nil
}
