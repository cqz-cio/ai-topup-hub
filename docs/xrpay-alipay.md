# 幸运木支付宝接入进度

2026-12-14。开发分支 `codex/xrpay-alipay` 基于 `main` 的 `1f07279`。已有易支付适配器，本分支补充了可以在新设备复现的离线测试。**没有启用商城渠道，没有完成真实付款、通知或发货验收。**

## 从新设备继续

在仓库根目录使用 `go.mod` 指定的 Go 版本（1.26.5）。首次运行需下载 Go 依赖。测试不需要生产配置、商户凭据、监控软件或商城数据库。

```sh
go test -count=1 -timeout 120s -run '^TestXRPayAlipayOffline$' -v ./internal/modules/payment/application
go test -count=1 -timeout 180s ./internal/modules/payment/...
```

[离线测试](../internal/modules/payment/application/xrpay_alipay_test.go)使用虚构商户、本地 HTTP 网关、内存 SQLite 和记录调用次数的模拟采购服务。跳转与扫码两种方式均走现有下单逻辑。回调经过 Gin 注册的真实 GET 和 POST 处理器。

| 模拟通知 | HTTP 响应正文 | 订单及采购 |
| --- | --- | --- |
| 签名、商户号、支付单号或金额错误 | `fail` | 待付款，未采购 |
| 已验签的 `WAIT_BUYER_PAY` | `success` | 待付款，未采购 |
| `TRADE_SUCCESS`，随后重复通知 | 两次均为 `success` | 已付款，累计一次采购调用 |

`success` 只说明本次通知已处理。判断付款要看验签后的交易状态、订单归属及实付金额。浏览器返回页不触发发货。

## 从哪里改

1. [支付服务](../internal/modules/payment/application/payment_service_provider.go)生成网关支付单号。`out_trade_no` 对应 `Payment.GatewayOrderNo`。
2. [易支付适配器](../internal/modules/payment/infrastructure/gateway/adapters/epay/adapter.go)和[网关实现](../internal/modules/payment/infrastructure/gateway/epay/epay.go)处理下单、签名与通知。候选组合是 `epay`、`v1`、`alipay`、`CNY`。现有请求按支付方式路由，没有指定幸运木的 `channel_id`。
3. [回调入口](../internal/modules/payment/transport/http/callback/form_callbacks.go)按支付单匹配渠道，再交给[业务层](../internal/modules/payment/application/payment_service_callback.go)处理。商城现有公网 API 由上海入口转发至新加坡后端。联调使用隔离环境的公网 HTTPS 域名，路径为 `/api/v1/payments/callback`。

按平台文档，候选网关基础路径是 `https://xrpay.xymzf.cn/xpay/epay`。客户端自动追加[跳转支付](https://xrpay.xymzf.cn/doc/epay_submit)的 `/submit.php` 或[扫码下单](https://xrpay.xymzf.cn/doc/epay_mapi)的 `/mapi.php`。离线测试只向本地回环地址发送请求。

## 尚待验证

- 商户后台已从「商家账单（自动配置）」改为「支付宝 → 自挂监控【通用】」。切换前的测试单创建失败。切换后尚未看到付款成功的订单。通道显示在线不足以证明监控端已绑定或能识别到账。
- [监控教程](https://www.yuque.com/lucky_fan/xymzf/vlhg7rae7gg6l39g)演示的是微信。支付宝账号入口在截图中可见，但支付宝的授权范围、经营码支持、Windows Server 断开远程桌面后能否继续监控、离线补单方式仍待核实。确认支付产品及商户协议允许实际线上商品和交易场景后再做实付测试。
- 对照[支付通知](https://xrpay.xymzf.cn/doc/epay_notify)确认成功状态。通用适配器还会接受 `TRADE_FINISHED`。如需限制，按渠道隔离并补充测试。继续验证支付方式、平台流水号与订单的对应关系、同额并发订单和漏通知查单，避免凭金额匹配发货。
- 联调时先隔离真实采购和发货。分别核对收款方账单、平台订单、[回调日志](https://xrpay.xymzf.cn/user/log/notify)和商城支付单，再验证重试只处理一次。通道测试和商城订单联调需要分别验收。

商户号、通道 ID 和支付宝应用 ID 用途不同。经典对接码含商户密钥，不要入库。换设备后从受控的凭据存储重新配置，轮换曾暴露的密钥并同步更新调用方。不要在仓库中存放私钥、登录信息、收款码、交易明细或原始日志。
