package application

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	cardsecretcontract "github.com/dujiao-next/internal/modules/cardsecret/contract"
	cardsecretdomain "github.com/dujiao-next/internal/modules/cardsecret/domain"
)

// ListCardSecretInput 卡密列表输入
type ListCardSecretInput struct {
	ProductID uint
	SKUID     uint
	BatchID   uint
	Status    string
	Secret    string
	BatchNo   string
	Page      int
	PageSize  int
}

// ListCardSecrets 获取卡密列表
func (s *Service) ListCardSecrets(input ListCardSecretInput) ([]cardsecretdomain.Secret, int64, error) {
	if input.SKUID > 0 && input.ProductID == 0 {
		return nil, 0, ErrInvalid
	}
	if input.ProductID > 0 && input.SKUID > 0 {
		if _, err := s.resolveCardSecretSKU(input.ProductID, input.SKUID); err != nil {
			return nil, 0, err
		}
	}

	items, total, err := s.secretRepo.List(cardsecretcontract.ListFilter{
		ProductID: input.ProductID,
		SKUID:     input.SKUID,
		BatchID:   input.BatchID,
		Status:    strings.TrimSpace(input.Status),
		Secret:    strings.TrimSpace(input.Secret),
		BatchNo:   strings.TrimSpace(input.BatchNo),
		Page:      input.Page,
		PageSize:  input.PageSize,
	})
	if err != nil {
		return nil, 0, ErrFetchFailed
	}
	return items, total, nil
}

func (s *Service) buildRepositoryFilter(input ListCardSecretInput) cardsecretcontract.ListFilter {
	return cardsecretcontract.ListFilter{
		ProductID: input.ProductID,
		SKUID:     input.SKUID,
		BatchID:   input.BatchID,
		Status:    strings.TrimSpace(input.Status),
		Secret:    strings.TrimSpace(input.Secret),
		BatchNo:   strings.TrimSpace(input.BatchNo),
		Page:      input.Page,
		PageSize:  input.PageSize,
	}
}

func (s *Service) hasListFilter(input ListCardSecretInput) bool {
	filter := s.buildRepositoryFilter(input)
	return filter.ProductID > 0 ||
		filter.SKUID > 0 ||
		filter.BatchID > 0 ||
		filter.Status != "" ||
		filter.Secret != "" ||
		filter.BatchNo != ""
}

// BatchUpdateCardSecretStatus 批量更新卡密状态
func (s *Service) BatchUpdateCardSecretStatus(ids []uint, batchID uint, filter ListCardSecretInput, status string) (int64, error) {
	normalizedStatus := strings.TrimSpace(status)
	switch normalizedStatus {
	case cardsecretdomain.StatusAvailable, cardsecretdomain.StatusReserved, cardsecretdomain.StatusUsed:
	default:
		return 0, ErrInvalid
	}
	normalizedIDs, err := s.resolveBatchTargetCardSecretIDs(ids, batchID, filter)
	if err != nil {
		return 0, err
	}
	if err := s.ensureEditableStock(normalizedIDs); err != nil {
		return 0, err
	}
	rows, err := s.secretRepo.BatchUpdateStatus(normalizedIDs, normalizedStatus, time.Now())
	if err != nil {
		return 0, ErrUpdateFailed
	}
	return rows, nil
}

// BatchDeleteCardSecrets 批量删除卡密
func (s *Service) BatchDeleteCardSecrets(ids []uint, batchID uint, filter ListCardSecretInput) (int64, error) {
	normalizedIDs, err := s.resolveBatchTargetCardSecretIDs(ids, batchID, filter)
	if err != nil {
		return 0, err
	}
	if err := s.ensureEditableStock(normalizedIDs); err != nil {
		return 0, err
	}
	rows, err := s.secretRepo.BatchDeleteByIDs(normalizedIDs)
	if err != nil {
		return 0, ErrDeleteFailed
	}
	return rows, nil
}

func (s *Service) ensureEditableStock(ids []uint) error {
	items, err := s.secretRepo.ListByIDs(ids)
	if err != nil {
		return ErrFetchFailed
	}
	for _, item := range items {
		if item.MappedCardID != nil {
			return ErrMappedStockEdit
		}
	}
	return nil
}

// UpdateCardSecret 更新卡密
func (s *Service) UpdateCardSecret(id uint, secret, status string) (*cardsecretdomain.Secret, error) {
	if id == 0 {
		return nil, ErrInvalid
	}
	item, err := s.secretRepo.GetByID(id)
	if err != nil {
		return nil, ErrFetchFailed
	}
	if item == nil {
		return nil, ErrNotFound
	}
	if item.MappedCardID != nil {
		return nil, ErrMappedStockEdit
	}
	trimmedSecret := strings.TrimSpace(secret)
	if trimmedSecret != "" {
		item.Secret = trimmedSecret
	}
	trimmedStatus := strings.TrimSpace(status)
	if trimmedStatus != "" {
		switch trimmedStatus {
		case cardsecretdomain.StatusAvailable, cardsecretdomain.StatusReserved, cardsecretdomain.StatusUsed:
			item.Status = trimmedStatus
		default:
			return nil, ErrInvalid
		}
	}
	item.UpdatedAt = time.Now()
	if err := s.secretRepo.Update(item); err != nil {
		return nil, ErrUpdateFailed
	}
	return item, nil
}

type MappedStockRequest struct {
	Provider  string `json:"provider"`
	Source    string `json:"source_code"`
	Ticket    string `json:"ticket"`
	SKUCode   string `json:"sku_code"`
	SKUID     uint   `json:"sku_id"`
	ProductID uint   `json:"product_id"`
	RequestID string `json:"request_id"`
	Confirmed bool   `json:"confirmed"`
}

type StockPreview struct {
	State      string                          `json:"state"`
	Plan       string                          `json:"plan,omitempty"`
	Variant    string                          `json:"variant,omitempty"`
	ManualPlan bool                            `json:"manual_plan,omitempty"`
	Ticket     string                          `json:"ticket,omitempty"`
	Target     *cardsecretcontract.StockTarget `json:"target,omitempty"`
}

type mappedStock struct {
	store      cardsecretcontract.MappedInventory
	management cardsecretcontract.Management
	issuer     cardsecretcontract.StockIssuer
}

func (s *Service) ConfigureMappedStock(store cardsecretcontract.MappedInventory, management cardsecretcontract.Management, issuer cardsecretcontract.StockIssuer) {
	s.mapped = &mappedStock{store, management, issuer}
}

var stockID = regexp.MustCompile(`^[A-Za-z0-9_-]{16,80}$`)
var maskedStockCode = regexp.MustCompile(`^PAIPLUS-•{10}-•{6}[A-HJ-NP-Z2-9]{4}$`)

func (s *Service) MappedStockTargets(ctx context.Context, actor uint) ([]cardsecretcontract.StockTarget, error) {
	m := s.mapped
	if m == nil || m.store == nil || m.management == nil || m.issuer == nil || actor == 0 {
		return nil, errors.New("卡密映射未配置。")
	}
	data, err := m.management.Call(ctx, "stock-targets", cardsecretcontract.ManagementInput{}, actor)
	if err != nil {
		return nil, err
	}
	var catalog struct {
		Codes []string `json:"sku_codes"`
	}
	if err := json.Unmarshal(data, &catalog); err != nil || catalog.Codes == nil {
		return nil, errors.New("无法读取可映射套餐。")
	}
	targets, err := m.store.StockTargets(catalog.Codes, 0, 0)
	if err != nil {
		return nil, err
	}
	allowed := make([]cardsecretcontract.StockTarget, 0, len(targets))
	for _, target := range targets {
		if m.issuer.AllowsStock(target.ProductID, target.ConnectionID) {
			allowed = append(allowed, target)
		}
	}
	return allowed, nil
}

func (m *mappedStock) target(code string, productID, skuID uint) (*cardsecretcontract.StockTarget, error) {
	rows, err := m.store.StockTargets([]string{code}, productID, skuID)
	if err != nil || len(rows) != 1 || !m.issuer.AllowsStock(rows[0].ProductID, rows[0].ConnectionID) {
		return nil, err
	}
	return &rows[0], nil
}

func (s *Service) MappedStock(ctx context.Context, commit bool, request MappedStockRequest, actor uint) (*StockPreview, error) {
	m := s.mapped
	if m == nil || m.store == nil || m.management == nil || m.issuer == nil || actor == 0 {
		return nil, errors.New("请先配置 PAIPLUS 发货和卡密管理服务。")
	}
	if commit {
		return m.commit(ctx, request, actor)
	}
	if (request.Provider != "legacy" && request.Provider != "wudi") || len(request.Source) == 0 || len(request.Source) > 128 {
		return &StockPreview{State: "invalid"}, nil
	}
	var target *cardsecretcontract.StockTarget
	var err error
	if request.ProductID != 0 || request.SKUID != 0 || request.SKUCode != "" {
		if request.ProductID == 0 || request.SKUID == 0 || request.SKUCode == "" || len(request.SKUCode) > 100 {
			return nil, ErrInvalid
		}
		target, err = m.target(request.SKUCode, request.ProductID, request.SKUID)
		if err != nil {
			return nil, err
		}
		if target == nil {
			return &StockPreview{State: "review"}, nil
		}
	}
	data, err := m.management.Call(ctx, "stock-check", cardsecretcontract.ManagementInput{Provider: request.Provider, SourceCode: request.Source, SKUCode: request.SKUCode, ProductID: request.ProductID, SKUID: request.SKUID}, actor)
	if err != nil {
		return nil, err
	}
	var reply struct {
		State      string
		Plan       string
		Variant    string
		Ticket     string
		SKUCode    string `json:"sku_code"`
		CardID     string `json:"card_id"`
		ManualPlan bool   `json:"manual_plan"`
	}
	if err = json.Unmarshal(data, &reply); err != nil {
		return nil, errors.New("无法读取上游核验结果。")
	}
	switch reply.State {
	case "invalid", "used", "duplicate", "review", "unavailable", "mismatch":
		return &StockPreview{State: reply.State, Plan: reply.Plan, Variant: reply.Variant}, nil
	case "ready":
	default:
		return &StockPreview{State: "review"}, nil
	}
	if reply.CardID != "" {
		found, err := m.store.HasMappedCard(reply.CardID)
		if err != nil {
			return nil, err
		}
		if found {
			return &StockPreview{State: "duplicate"}, nil
		}
	}
	if target == nil {
		target, err = m.target(reply.SKUCode, 0, 0)
		if err != nil {
			return nil, err
		}
	}
	if target == nil || target.SKUCode != reply.SKUCode || reply.Ticket == "" {
		return &StockPreview{State: "review", Plan: reply.Plan, Variant: reply.Variant}, nil
	}
	return &StockPreview{State: "ready", Plan: reply.Plan, Variant: reply.Variant, Target: target, Ticket: reply.Ticket, ManualPlan: reply.ManualPlan}, nil
}

func (m *mappedStock) commit(ctx context.Context, r MappedStockRequest, actor uint) (*StockPreview, error) {
	if !r.Confirmed || !stockID.MatchString(r.RequestID) || len(r.Ticket) == 0 || len(r.Ticket) > 4096 || len(r.SKUCode) > 100 {
		return nil, ErrInvalid
	}
	target, err := m.target(r.SKUCode, r.ProductID, r.SKUID)
	if err != nil {
		return nil, err
	}
	if target == nil || r.ProductID == 0 || r.SKUID == 0 {
		return nil, errors.New("商品规格已变化，请重新核验。")
	}
	data, err := m.management.Call(ctx, "stock-issue", cardsecretcontract.ManagementInput{Ticket: r.Ticket, SKUCode: target.SKUCode, SKUID: target.SKUID, ProductID: target.ProductID, Label: target.ProductName}, actor)
	if err != nil {
		return nil, err
	}
	var issued struct {
		CardID     string `json:"card_id"`
		Masked     string
		SourceSite string `json:"source_site"`
		SKUCode    string `json:"sku_code"`
	}
	if json.Unmarshal(data, &issued) != nil || !stockID.MatchString(issued.CardID) || !maskedStockCode.MatchString(issued.Masked) || issued.SKUCode != target.SKUCode || (issued.SourceSite != "cdk.bar" && issued.SourceSite != "wudi.cdk.bar") {
		return nil, errors.New("兑换站返回的映射信息不完整。")
	}
	created, err := m.store.InsertMappedCard(*target, issued.CardID, issued.Masked, issued.SourceSite, r.RequestID, actor)
	if err != nil {
		return nil, err
	}
	state := "duplicate"
	if created {
		state = "imported"
		if issued.SourceSite == "cdk.bar" {
			state = "held"
		}
	}
	return &StockPreview{State: state, Target: target}, nil
}
