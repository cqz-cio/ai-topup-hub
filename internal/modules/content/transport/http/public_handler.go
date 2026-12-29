package contenthttp

import (
	"context"
	"errors"
	"strconv"

	"github.com/dujiao-next/internal/constants"
	contentapp "github.com/dujiao-next/internal/modules/content/application"
	contentcontract "github.com/dujiao-next/internal/modules/content/contract"
	contentdomain "github.com/dujiao-next/internal/modules/content/domain"
	contentpresenter "github.com/dujiao-next/internal/modules/content/transport/presenter"
	memberleveldomain "github.com/dujiao-next/internal/modules/memberlevel/domain"
	"github.com/dujiao-next/internal/platform/http/ginutil"
	"github.com/dujiao-next/internal/platform/http/response"
	"github.com/gin-gonic/gin"
)

// PublicPostQueries 是公开 Content Handler 实际需要的文章读取能力。
type PublicPostQueries interface {
	ListPublic(ctx context.Context, query contentapp.PublicPostQuery) ([]contentdomain.Post, int64, error)
	GetPublicBySlug(ctx context.Context, slug string) (*contentdomain.Post, error)
	ListRelatedProducts(ctx context.Context, postID uint) ([]contentcontract.RelatedProduct, error)
}

// PublicPostCategoryQueries 是公开 Handler 实际需要的分类读取能力。
type PublicPostCategoryQueries interface {
	ListActive(ctx context.Context) ([]contentdomain.PostCategory, error)
}

// PublicBannerQueries 是公开 Handler 实际需要的 Banner 读取能力。
type PublicBannerQueries interface {
	ListPublic(ctx context.Context, query contentapp.PublicBannerQuery) ([]contentdomain.Banner, error)
}

// PublicHandler 处理 Content 公开 HTTP 接口，仅持有窄用例依赖。
type PublicHandler struct {
	optionalAuth gin.HandlerFunc
	xCatalog     func(uint) (memberleveldomain.XCatalog, error)
	posts        PublicPostQueries
	categories   PublicPostCategoryQueries
	banners      PublicBannerQueries
}

// NewPublicHandler 创建公开 Content Handler。
func NewPublicHandler(posts PublicPostQueries, categories PublicPostCategoryQueries, banners PublicBannerQueries) *PublicHandler {
	return &PublicHandler{posts: posts, categories: categories, banners: banners}
}

// A separate value keeps anonymous document rendering independent of user state.
func (h PublicHandler) WithXCatalog(read func(uint) (memberleveldomain.XCatalog, error), auth gin.HandlerFunc) *PublicHandler {
	h.optionalAuth = auth
	h.xCatalog = read
	return &h
}

// GetPosts 获取公开文章或公告列表。
func (h *PublicHandler) GetPosts(c *gin.Context) {
	page, pageSize := ginutil.ParsePagination(c)
	posts, total, err := h.ReadPublishedPosts(c.Request.Context(), contentapp.PublicPostQuery{
		Type:     c.Query("type"),
		Search:   c.Query("search"),
		Page:     page,
		PageSize: pageSize,
	})
	if err != nil {
		ginutil.RespondError(c, response.CodeInternal, "error.post_fetch_failed", err)
		return
	}

	pagination := response.BuildPagination(page, pageSize, total)
	response.SuccessWithPage(c, posts, pagination)
}

// ReadPublishedPosts shares exactly the published-only API projection with HTML lists.
func (h *PublicHandler) ReadPublishedPosts(ctx context.Context, query contentapp.PublicPostQuery) ([]contentpresenter.PostResp, int64, error) {
	posts, total, err := h.posts.ListPublic(ctx, query)
	if err != nil {
		return nil, 0, err
	}
	return contentpresenter.NewPostRespList(posts), total, nil
}

// GetPostBySlug 根据 slug 获取公开文章详情。
func (h *PublicHandler) GetPostBySlug(c *gin.Context) {
	result, err := h.ReadPublishedPost(c.Request.Context(), c.Param("slug"))
	if err != nil {
		if errors.Is(err, contentcontract.ErrNotFound) {
			ginutil.RespondError(c, response.CodeNotFound, "error.post_not_found", nil)
			return
		}
		ginutil.RespondError(c, response.CodeInternal, "error.post_fetch_failed", err)
		return
	}

	c.Header("Cache-Control", "private, no-store")
	c.Writer.Header().Add("Vary", "Authorization")
	if uid := c.GetUint("user_id"); uid > 0 && h.xCatalog != nil && len(result.RelatedProducts) > 0 {
		prices, err := h.xCatalog(uid)
		if err != nil {
			ginutil.RespondError(c, response.CodeInternal, "error.post_fetch_failed", err)
			return
		}
		if prices != nil {
			visible := make([]contentpresenter.RelatedProductCard, 0, len(result.RelatedProducts))
			for _, card := range result.RelatedProducts {
				if rows := prices[card.ID]; len(rows) > 0 {
					card.PriceAmount = rows[0].PriceAmount
					visible = append(visible, card)
				}
			}
			result.RelatedProducts = visible
		}
	}
	response.Success(c, result)
}

// ReadPublishedPost shares the public API projection with HTML documents.
func (h *PublicHandler) ReadPublishedPost(ctx context.Context, slug string) (contentpresenter.PostResp, error) {
	post, err := h.posts.GetPublicBySlug(ctx, slug)
	if err != nil {
		return contentpresenter.PostResp{}, err
	}
	result := contentpresenter.NewPostResp(post)
	if post.Type == constants.PostTypeBlog {
		if products, err := h.posts.ListRelatedProducts(ctx, post.ID); err == nil {
			result.RelatedProducts = contentpresenter.NewRelatedProductCardList(products)
		}
	}
	return result, nil
}

// GetPublicBanners 获取公开 Banner 列表。
func (h *PublicHandler) GetPublicBanners(c *gin.Context) {
	limit, _ := strconv.Atoi(c.DefaultQuery("limit", "10"))
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}

	banners, err := h.banners.ListPublic(c.Request.Context(), contentapp.PublicBannerQuery{
		Position: c.DefaultQuery("position", constants.BannerPositionHomeHero),
		Limit:    limit,
	})
	if err != nil {
		ginutil.RespondError(c, response.CodeInternal, "error.banner_fetch_failed", err)
		return
	}
	response.Success(c, contentpresenter.NewBannerRespList(banners))
}

// GetPostCategories 获取公开文章分类平铺列表。
func (h *PublicHandler) GetPostCategories(c *gin.Context) {
	categories, err := h.categories.ListActive(c.Request.Context())
	if err != nil {
		ginutil.RespondError(c, response.CodeInternal, "error.post_category_fetch_failed", err)
		return
	}
	response.Success(c, newPostCategoryDTOs(categories))
}
