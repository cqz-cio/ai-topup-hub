package app

import (
	"errors"

	"github.com/dujiao-next/internal/app/container"
	"github.com/dujiao-next/internal/app/httpserver"
	"github.com/dujiao-next/internal/app/jobs"
	jobconsumer "github.com/dujiao-next/internal/app/jobs/consumer"
	"github.com/dujiao-next/internal/config"
)

// BuildRunner 构建服务运行器
func BuildRunner(cfg *config.Config, mode string) (*Runner, error) {
	if cfg == nil {
		return nil, errors.New("config is nil")
	}

	dependencies, err := container.NewContainer(cfg)
	if err != nil {
		return nil, err
	}
	dependencies.RuntimeMode = mode
	if mode == ModeCheckout {
		// Paid upstream orders remain awaiting fulfillment until procurement is
		// explicitly enabled. Do not create or enqueue purchases in this mode.
		dependencies.PaymentService.SetProcurementService(nil)
	}

	var services []Service
	dependencies.MemberRewardsEnabled = rewardEnabled
	dependencies.OrderService.SetRewardPolicy(rewardEnabled, dependencies.PromotionRepo.LoadMerchantFees)
	if mode == ModeStorefront || mode == ModeWorker || mode == ModeAll {
		services = append(services, &rewardWorker{c: dependencies})
		delivery, err := prepareDeliveryWorker(dependencies)
		if err != nil {
			return nil, err
		}
		if delivery != nil {
			services = append(services, delivery)
		}
	}
	// Install the same gate in an API-only process, but never start a second
	// lookup loop there. Until a worker has checked in, new payments wait.
	safety, err := setupXRPay(dependencies)
	if err != nil {
		return nil, err
	}
	if safety != nil && (mode == ModeAll || mode == ModeWorker || mode == ModeStorefront || mode == ModeCheckout) {
		services = append(services, &xrpayWorker{safety})
	}
	if dependencies.BSCUSDTService != nil && (mode == ModeAll || mode == ModeWorker || mode == ModeCheckout || mode == ModeStorefront) {
		services = append(services, &bscUSDTWorker{service: dependencies.BSCUSDTService, network: "bsc"})
	}
	if dependencies.PlasmaUSDTService != nil && (mode == ModeAll || mode == ModeWorker || mode == ModeCheckout || mode == ModeStorefront) {
		services = append(services, &bscUSDTWorker{service: dependencies.PlasmaUSDTService, network: "plasma"})
	}
	if dependencies.TronUSDTService != nil && (mode == ModeAll || mode == ModeWorker || mode == ModeCheckout || mode == ModeStorefront) {
		services = append(services, &bscUSDTWorker{service: dependencies.TronUSDTService, network: "tron"})
	}
	if dependencies.AutoRechargeService != nil && (mode == ModeAll || mode == ModeWorker) {
		services = append(services, &autoRechargeWorker{service: dependencies.AutoRechargeService})
	}

	// 初始化 HTTP 服务
	if mode == ModeAll || mode == ModeAPI || mode == ModeCheckout || mode == ModeStorefront {
		engine := httpserver.SetupRouter(cfg, dependencies)
		addr := cfg.Server.Host + ":" + cfg.Server.Port
		httpService := NewHTTPService(addr, engine)
		services = append(services, httpService)
	}

	// 初始化 Worker 服务
	if mode == ModeAll || mode == ModeWorker {
		consumer := jobconsumer.New(dependencies)
		workerService, err := jobs.NewService(&cfg.Queue, consumer)
		if err != nil {
			return nil, err
		}
		services = append(services, workerService)
	}
	if mode == ModeCheckout {
		consumer := jobconsumer.New(dependencies)
		workerService, err := jobs.NewCheckoutService(&cfg.Queue, consumer)
		if err != nil {
			return nil, err
		}
		services = append(services, workerService)
	}
	if mode == ModeStorefront {
		workerService, err := jobs.NewStorefrontService(&cfg.Queue, jobconsumer.New(dependencies))
		if err != nil {
			return nil, err
		}
		services = append(services, workerService)
	}

	// 如果没有服务被启动（例如模式错误或配置导致都没起），应该报错或至少打日志
	if len(services) == 0 {
		return nil, errors.New("no services initialized (check mode and config)")
	}

	return NewRunner(services...), nil
}

// Run 应用启动入口
func Run(opts Options) error {
	opts = normalizeOptions(opts)
	if opts.Config == nil {
		return errors.New("config is nil")
	}

	runner, err := BuildRunner(opts.Config, opts.Mode)
	if err != nil {
		return err
	}

	addr := opts.Config.Server.Host + ":" + opts.Config.Server.Port
	opts.Logger.Infow("app_start", "addr", addr, "mode", opts.Mode)
	return RunWithOptions(runner, opts)
}
