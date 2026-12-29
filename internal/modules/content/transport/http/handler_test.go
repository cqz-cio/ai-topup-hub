package contenthttp

import (
	"context"
	"encoding/json"
	"github.com/dujiao-next/internal/constants"
	memberleveldomain "github.com/dujiao-next/internal/modules/memberlevel/domain"
	"github.com/dujiao-next/internal/shared/money"
	"github.com/shopspring/decimal"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	contentapp "github.com/dujiao-next/internal/modules/content/application"
	contentcontract "github.com/dujiao-next/internal/modules/content/contract"
	contentdomain "github.com/dujiao-next/internal/modules/content/domain"
	"github.com/gin-gonic/gin"
)

type requestContextKey struct{}

func TestPublicHandlerPassesRequestContextToUseCase(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	posts := &publicPostQueriesStub{}
	handler := NewPublicHandler(posts, nil, nil)
	router := gin.New()
	router.GET("/posts", handler.GetPosts)

	requestContext, cancel := context.WithCancel(context.WithValue(context.Background(), requestContextKey{}, "request-value"))
	cancel()
	request := httptest.NewRequest(http.MethodGet, "/posts?type=blog&page=2&page_size=5", nil).WithContext(requestContext)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if posts.receivedContext == nil {
		t.Fatal("use case did not receive a context")
	}
	if got := posts.receivedContext.Value(requestContextKey{}); got != "request-value" {
		t.Fatalf("context value = %v, want request-value", got)
	}
	if posts.receivedContext.Err() != context.Canceled {
		t.Fatalf("context error = %v, want context.Canceled", posts.receivedContext.Err())
	}
	if posts.receivedQuery.Type != "blog" || posts.receivedQuery.Page != 2 || posts.receivedQuery.PageSize != 5 {
		t.Fatalf("query mapping mismatch: %#v", posts.receivedQuery)
	}
}

func TestAdminHandlerPassesRequestContextToUseCase(t *testing.T) {
	t.Parallel()
	gin.SetMode(gin.TestMode)

	media := &adminMediaUseCasesStub{}
	handler := NewAdminHandler(nil, nil, nil, media)
	router := gin.New()
	router.GET("/media", handler.GetAdminMedia)

	requestContext := context.WithValue(context.Background(), requestContextKey{}, "admin-request")
	request := httptest.NewRequest(http.MethodGet, "/media?scene=post&page=3&page_size=15", nil).WithContext(requestContext)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if media.receivedContext == nil || media.receivedContext.Value(requestContextKey{}) != "admin-request" {
		t.Fatalf("admin use case received wrong context: %v", media.receivedContext)
	}
	if media.receivedQuery.Scene != "post" || media.receivedQuery.Page != 3 || media.receivedQuery.PageSize != 15 {
		t.Fatalf("media query mapping mismatch: %#v", media.receivedQuery)
	}
}

type publicPostQueriesStub struct {
	receivedContext context.Context
	receivedQuery   contentapp.PublicPostQuery
}

var _ PublicPostQueries = (*publicPostQueriesStub)(nil)

func (s *publicPostQueriesStub) ListPublic(ctx context.Context, query contentapp.PublicPostQuery) ([]contentdomain.Post, int64, error) {
	s.receivedContext = ctx
	s.receivedQuery = query
	return []contentdomain.Post{}, 0, nil
}

func (s *publicPostQueriesStub) GetPublicBySlug(context.Context, string) (*contentdomain.Post, error) {
	return nil, contentcontract.ErrNotFound
}

func (s *publicPostQueriesStub) ListRelatedProducts(context.Context, uint) ([]contentcontract.RelatedProduct, error) {
	return nil, nil
}

type adminMediaUseCasesStub struct {
	receivedContext context.Context
	receivedQuery   contentapp.MediaListQuery
}

var _ AdminMediaUseCases = (*adminMediaUseCasesStub)(nil)

func (s *adminMediaUseCasesStub) List(ctx context.Context, query contentapp.MediaListQuery) ([]contentdomain.Media, int64, error) {
	s.receivedContext = ctx
	s.receivedQuery = query
	return []contentdomain.Media{}, 0, nil
}

func (s *adminMediaUseCasesStub) Rename(context.Context, uint, string) error { return nil }
func (s *adminMediaUseCasesStub) Delete(context.Context, uint) error         { return nil }
func (s *adminMediaUseCasesStub) BatchDelete(context.Context, []uint) (int, []uint) {
	return 0, []uint{}
}

type productCardPosts struct{ publicPostQueriesStub }

func (productCardPosts) GetPublicBySlug(context.Context, string) (*contentdomain.Post, error) {
	return &contentdomain.Post{ID: 1, Type: constants.PostTypeBlog, Slug: "guide"}, nil
}

func (productCardPosts) ListRelatedProducts(context.Context, uint) ([]contentcontract.RelatedProduct, error) {
	return []contentcontract.RelatedProduct{
		{ID: 1, IsActive: true, Slug: "plus", PriceAmount: money.FromDecimal(decimal.NewFromInt(130))},
		{ID: 2, IsActive: true, Slug: "pro", PriceAmount: money.FromDecimal(decimal.NewFromInt(700))},
	}, nil
}

func TestXArticleCardsUseTheSamePriceBookAsProducts(t *testing.T) {
	h := NewPublicHandler(&productCardPosts{}, nil, nil).WithXCatalog(func(uid uint) (memberleveldomain.XCatalog, error) {
		return memberleveldomain.XCatalog{1: {{ProductID: 1, SKUID: 11, PriceAmount: money.FromDecimal(decimal.NewFromInt(149))}}}, nil
	}, func(c *gin.Context) {
		if c.GetHeader("Authorization") != "" {
			c.Set("user_id", uint(1))
		}
		c.Next()
	})
	router := gin.New()
	RegisterPublicRoutes(router, h)
	for _, x := range []bool{false, true, false} {
		req := httptest.NewRequest(http.MethodGet, "/posts/guide", nil)
		if x {
			req.Header.Set("Authorization", "Bearer fixture")
		}
		res := httptest.NewRecorder()
		router.ServeHTTP(res, req)
		if !strings.Contains(res.Header().Get("Cache-Control"), "no-store") || res.Header().Get("Vary") != "Authorization" {
			t.Fatal("article cards can be cached across accounts")
		}
		var payload struct {
			Data struct {
				Cards []struct {
					ID    uint
					Price money.Amount `json:"price_amount"`
				} `json:"related_products"`
			} `json:"data"`
		}
		if err := json.Unmarshal(res.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		cards := payload.Data.Cards
		count, amount := 2, int64(130)
		if x {
			count, amount = 1, 149
		}
		if len(cards) != count || cards[0].ID != 1 || !cards[0].Price.Decimal.Equal(decimal.NewFromInt(amount)) {
			t.Fatalf("X=%t, unexpected article recommendations %s", x, res.Body.String())
		}
	}
}
