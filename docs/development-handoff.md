# π星卡社开发交接 · 2026 年 12 月 29 日

新电脑从 **`codex/handoff-20261229`** 开始。先核对提交，再建自己的开发分支。只拉取 `main` 会缺少本次整理的进度。

## 第一次检出

```sh
git clone -c core.autocrlf=false --branch codex/handoff-20261229 https://github.com/cqz-cio/ai-topup-hub.git ai-topup-hub-handoff
cd ai-topup-hub-handoff
python scripts/verify-handoff.py
```

核验脚本默认比较本地保存的远端交接分支、当前提交和工作区，输出提交号与源码树编号。需要精确锁定某次交接时，使用 `python scripts/verify-handoff.py --commit <40位提交号>`。请把占位符替换为交接消息中的完整提交号。该脚本离线执行，已有克隆先执行 `git fetch origin`。如果遇到本地改动，请保留原目录并重新克隆到空目录，不要强行重置。

通过后可执行 `git switch -c codex/next-task`，把分支名改成自己的任务名。新会话请打开这份克隆的根目录，让 Codex 先读 `AGENTS.md` 和本文。交接分支保留为可复现的起点。

## 本地启动

本次验证使用 Go 1.26.5、Node.js 24.15.0、pnpm 10.34.3 和 Python 3.14。需要 Git 和 npm。若系统只有 `python3`，将下文的 `python` 替换为 `python3`。必须使用干净的终端环境，避免继承指向生产的数据库、邮件、支付、管理员或代理配置。Viper 环境变量可以覆盖本地配置。

**商城 API**　在项目根目录执行。初始化只使用 Python 标准库。首次下载模块需要正常的依赖源。

```sh
python scripts/init-dev.py
go mod download
go run ./cmd/server -mode api
```

健康检查访问 [127.0.0.1:8080/health](http://127.0.0.1:8080/health)，预期返回 `{"status":"ok"}`。新配置使用本地 `db/dujiao.dev.db`，关闭 Redis、任务队列和邮件。管理员 `local_admin` 的随机密码在本机 `config.yml` 的 `bootstrap` 段。脚本再次运行会保留已有配置。不要提交此文件，不要迁移旧机器的真实库或生产密钥。

**商城和后台**　分别在两个新终端从根目录执行，开发服务只监听回环地址。

```sh
cd frontend/user
pnpm install --frozen-lockfile
pnpm run dev --host 127.0.0.1
```

```sh
cd frontend/admin
pnpm install --frozen-lockfile
pnpm run dev --host 127.0.0.1
```

商城使用 5173，后台使用 5174。独立客服代理指向 8085，代码在 `cmd/support-agent`。空数据库不会自动带入经营中的商品、会员、订单或博客。独立客服和任务进程不随上面的 API 模式启动。

**兑换站**　在 `redemption-center` 下执行 `npm ci`，再执行 `npm run dev:api` 启动模拟后端。另一终端在同目录执行 `npm run dev`。前端使用 5190，模拟后端默认使用 8190。保持模拟模式，使用虚构数据。运行结束在相应终端按 Ctrl+C。

## 当前开发进度

本分支以 `bfc9ea7651f276a1afc8bd8293e4159463fadbc7` 为基线，合入商城、管理后台和兑换站的开发源码及测试。请先阅读任务涉及的模块和测试。主线原有的发布记录属于历史资料。这个开发分支没有执行生产发布。

- **支付与订单**　X 客户的支付宝免手续费优先于个人商品费率。保留老支付的金额快照和原有钱包规则。改动时同时验证同额排队、重复回调、退款去向和成本保护。
- **会员和交付**　回购券有效期 45 天，涉及月度进度、到期提醒和历史券识别。整单完成后才通知会员。保留交付游标和邮件记录，勿在开发环境启用真实发券、交付邮件或历史补发任务。
- **商城与后台**　使用 `frontend/user`、`frontend/admin` 和 `frontend/shared`。公开页、登录、找回密码分别验证。保留慢加载提示、重试、全站 IP 封禁与下单风控分离。商城和兑换站使用亮色。
- **兑换与采购**　保留逐卡来源核对、订阅剩余时长、点数面额验证、手动状态保护及待核实流程。遇到归属冲突停止操作，不跨站试兑或重复采购。模拟测试使用虚构凭据和卡号。
- **开发边界**　公开版没有带入本次新增的生产运维文件、历史发布补丁或独立客服商品快照，仓库中已有的客服数据和发布说明沿用基线。账号策略和 IP 同步回执路径分别通过 `ACCOUNT_PROTECTION_POLICY` 和 `IP_ACCESS_RECEIPT_PATH` 指定。发布目录缺少策略时停止启动，未提供回执时显示未核实。兑换服务如启用库存锁，要求 `REDEMPTION_STOCK_LOCK` 与 `REDEMPTION_STOCK_LOCK_ALLOWED` 一致。本地模拟无需设置这些变量。请勿将此版本直接部署到正式环境。

## 如何复测

| 在哪个目录执行 | 命令 |
| --- | --- |
| 根目录 | `go vet ./...`、`go test -count=1 -timeout 90s ./...`、`go build -o work/shop-dev ./cmd/server` |
| `frontend/user`、`frontend/admin` | 分别执行 `pnpm test` 和 `pnpm build` |
| `redemption-center` | 先 `npm run build`，再 `node --test --test-concurrency=1 --test-timeout=24000 "tests/*.test.mjs"` |

Windows 上的全量 Go 回归在 `internal/logger` 和 `internal/selfupdate` 存在文件句柄、权限和锁相关失败，主线同样可复现。这两个包已在本机 Linux 环境单独复测。外部集成测试需要各自的独立测试环境。

仓库只同步跟踪文件。个人会话、插件、技能、环境变量、运行依赖、本机配置和业务数据需分开管理。新会话可以从以下指令开始。

> 先读 AGENTS.md 和 docs/development-handoff.md，核对交接提交及当前工作区，保留已有改动。根据这次的任务检查相应测试。只在本地开发，未经明确授权不要提交、推送、部署或调用真实业务服务。
