package architecture

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestProcurementUsesCompleteVerticalLayout(t *testing.T) {
	repositoryRoot := findRepositoryRoot(t)
	moduleRoot := filepath.Join(repositoryRoot, "internal", "modules", "procurement")
	applicationRoot := filepath.Join(moduleRoot, "application")
	contractRoot := filepath.Join(moduleRoot, "contract")
	domainRoot := filepath.Join(moduleRoot, "domain")
	storeRoot := filepath.Join(moduleRoot, "infrastructure", "gormstore")
	orderReaderRoot := filepath.Join(moduleRoot, "infrastructure", "orderreader")
	mappingReaderRoot := filepath.Join(moduleRoot, "infrastructure", "mappingreader")
	upstreamGatewayRoot := filepath.Join(moduleRoot, "infrastructure", "upstreamgateway")
	queueAdapterRoot := filepath.Join(moduleRoot, "infrastructure", "queueadapter")
	notificationAdapterRoot := filepath.Join(moduleRoot, "infrastructure", "notificationadapter")
	transportRoot := filepath.Join(moduleRoot, "transport", "http")
	integrationTestRoot := filepath.Join(moduleRoot, "integrationtest")

	production, total := countDirectGoFiles(t, moduleRoot)
	if production != 0 || total != 0 {
		t.Fatalf("procurement module root must remain structural only, got production=%d total=%d", production, total)
	}
	assertDirectoryGoFileBudget(t, applicationRoot, 13) // read-only balance recovery owns a separate application service
	assertDirectoryGoFileBudget(t, contractRoot, 4)
	assertDirectoryGoFileBudget(t, domainRoot, 3)
	assertDirectoryGoFileBudget(t, storeRoot, 4)
	assertDirectoryGoFileBudget(t, orderReaderRoot, 1)
	assertDirectoryGoFileBudget(t, mappingReaderRoot, 1)
	assertDirectoryGoFileBudget(t, upstreamGatewayRoot, 1)
	assertDirectoryGoFileBudget(t, queueAdapterRoot, 1)
	assertDirectoryGoFileBudget(t, notificationAdapterRoot, 2)
	assertDirectoryGoFileBudget(t, transportRoot, 2)
	assertDirectoryGoFileBudget(t, integrationTestRoot, 8) // durable balance recovery integration coverage

	assertFileDeclaresTypes(t, filepath.Join(applicationRoot, "service.go"), []string{"Service", "Options"})
	assertFileDeclaresFunctions(t, filepath.Join(applicationRoot, "service.go"), []string{"NewService"})
	assertFileDeclaresTypes(t, filepath.Join(contractRoot, "ports.go"), []string{
		"Repository", "OrderRepository", "ProductMappingReader", "SKUMappingReader", "ConnectionProvider",
		"Enqueuer", "OrderLifecycle", "DownstreamCallbackEnqueuer", "BotFulfillmentNotifier", "FailureNotifier",
		"SubmissionClaimer", "RecoveryReader",
	})
	assertFileDeclaresTypes(t, filepath.Join(contractRoot, "types.go"), []string{
		"ListFilter", "Fulfillment", "CreateOrderRequest", "CreateOrderResult", "UpstreamOrder", "UpstreamConnection", "UseCase",
		"ReferencedOrderConnection", "SingleSubmissionConnection",
	})
	assertFileDeclaresTypes(t, filepath.Join(domainRoot, "order.go"), []string{"Order", "LocalOrder", "LocalOrderItem"})
	assertFileDeclaresTypes(t, filepath.Join(domainRoot, "purchase_window.go"), []string{"PurchaseWindow"})
	assertFileDeclaresTypes(t, filepath.Join(storeRoot, "store.go"), []string{"Store"})
	assertFileDeclaresTypes(t, filepath.Join(orderReaderRoot, "reader.go"), []string{"Reader"})
	assertFileDeclaresTypes(t, filepath.Join(upstreamGatewayRoot, "gateway.go"), []string{"Gateway"})
	assertFileDeclaresTypes(t, filepath.Join(storeRoot, "lifecycle.go"), []string{"Lifecycle"})
	assertFileDeclaresTypes(t, filepath.Join(transportRoot, "admin_handler.go"), []string{"AdminHandler", "Service"})
	assertFileDeclaresFunctions(t, filepath.Join(transportRoot, "routes.go"), []string{"RegisterAdminRoutes"})

	expected := map[string][]string{
		"service.go":           {"NewService"},
		"payment_readiness.go": {"SetBalanceNotifier", "unavailableBalance", "fundingNeeds", "CheckPaymentBalance", "ReadPaymentBalanceNotice"},
		"recovery.go":          {"RecoverPaidOrders"},
		"purchase_window.go":   {"orderWithinPurchaseWindow", "procurementWithinPurchaseWindow"},
		"create.go":            {"CreateForOrder", "createProcurementForSingleOrder", "hasUpstreamItems"},
		"submit.go": {
			"SubmitToUpstream", "markProcurementError", "rejectProcurement",
			"rollbackLocalOrderOnProcurementFailure", "notifyProcurementFailure", "handleSubmitFailure",
			"isRetryableErrorCode", "parseRetryIntervals", "requiresSingleSubmission", "markSubmissionUnknown",
		},
		"callback.go": {
			"rewriteWithOrderSource", "sameSupplierOrder",
			"HandleUpstreamCallback", "createUpstreamFulfillment", "isUpstreamTransitionAllowed"},
		"poll.go": {
			"readSupplierOrder",
			"PollUpstreamStatus", "requeuePoll", "SyncAcceptedOrders", "mapProcurementUpstreamStatus", "getReferencedUpstreamOrder"},
		"query.go": {
			"GetByID", "GetByLocalOrderNo", "List", "StatsByStatus", "FillParentOrderNo", "fillParentOrderNos",
			"applyProcurementLocalRefundedAmountFallback", "shouldSyncUpstreamRefundStatus",
			"normalizeProcurementUpstreamStatus", "buildUpstreamRefundRecords", "parseUpstreamRefundRecordCreatedAt",
			"fillUpstreamRefundRecordsForProcurementOrder", "isPositiveUpstreamRefundAmount",
			"fillUpstreamRefundRecordsForProcurementOrders", "CustomerFulfillmentIssue",
		},
		"manual.go": {"RetryManual", "CancelManual"},
	}
	for file, want := range expected {
		parsed := parseProductionGoFile(t, filepath.Join(applicationRoot, file))
		got := declaredFunctionNames(parsed)
		sort.Strings(want)
		sort.Strings(got)
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("%s function ownership mismatch\nwant: %v\ngot:  %v", file, want, got)
		}
	}

	for _, forbiddenImport := range []string{
		moduleImportPath + "/internal/models",
		moduleImportPath + "/internal/queue",
		moduleImportPath + "/internal/upstream",
		moduleImportPath + "/internal/repository",
		moduleImportPath + "/internal/modules/siteconnection",
		moduleImportPath + "/internal/modules/notification",
		moduleImportPath + "/internal/modules/catalog/mapping",
		"github.com/gin-gonic/gin",
		"gorm.io/gorm",
	} {
		assertProductionImportsAbsent(t, applicationRoot, forbiddenImport)
	}
	for _, root := range []string{contractRoot, domainRoot} {
		assertProductionImportsAbsent(t, root, moduleImportPath+"/internal/models")
		assertProductionImportsAbsent(t, root, moduleImportPath+"/internal/repository")
		assertProductionImportsAbsent(t, root, "github.com/gin-gonic/gin")
		assertProductionImportsAbsent(t, root, "gorm.io/gorm")
	}
	assertProductionImportsAbsent(t, transportRoot, moduleImportPath+"/internal/models")

	for _, relativePath := range legacyProcurementPaths() {
		path := filepath.Join(repositoryRoot, filepath.FromSlash(relativePath))
		if _, err := os.Stat(path); err == nil {
			t.Errorf("legacy procurement path must not return: %s", relativePath)
		} else if !os.IsNotExist(err) {
			t.Fatalf("stat %s: %v", relativePath, err)
		}
	}
}

func legacyProcurementPaths() []string {
	return []string{
		"internal/models/procurement_order.go",
		"internal/repository/procurement_order_repository.go",
		"internal/http/handlers/admin/admin_procurement_order.go",
		"internal/service/procurement_order_service.go",
		"internal/service/procurement_order_create.go",
		"internal/service/procurement_order_submit.go",
		"internal/service/procurement_order_callback.go",
		"internal/service/procurement_order_poll.go",
		"internal/service/procurement_order_query.go",
		"internal/service/procurement_order_manual.go",
		"internal/service/procurement_order_lifecycle.go",
		"internal/modules/procurement/service.go",
		"internal/modules/procurement/create.go",
		"internal/modules/procurement/submit.go",
		"internal/modules/procurement/callback.go",
		"internal/modules/procurement/poll.go",
		"internal/modules/procurement/query.go",
		"internal/modules/procurement/manual.go",
		"internal/modules/procurement/rules_test.go",
		"internal/modules/procurement/store",
		"internal/modules/procurement/infrastructure/orderlifecycle",
		"internal/transport/http/procurement",
		"internal/integration/procurement",
	}
}
