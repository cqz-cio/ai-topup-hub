# π星卡社 X 客户独立定价

与 2026-12-29 已发布的 X 功能对应的主干源码。原有 X 标识和支付宝免手续费沿用 PR #20。此次归档不在生产执行数据库迁移或重发商城。

## 店主使用

- 后台打开「商品管理 → X 客户价」，国内价只读。输入大于零、最多两位小数的人民币价格。在定价面板预览 X 客户可见商品，核对后再保存。预览看的是当前表格，不会代替保存。
- 规格外网价优先，其次取商品外网价。两项均空时该规格不可见且不可买。要隐藏整款，清空该商品及所有规格的外网价。只清空规格价会恢复继承商品价。
- 商品默认价同样覆盖以后上架的新规格。下架不删价，再上架前请检查旧价。商品、分类和规格仍受原有上架状态限制，库存与国内商城共用。
- 普通账号和游客保留原有国内目录。X 账号的目录、详情、相关推荐、文章商品卡、购物车和订单计算使用独立价，不叠加个人价、等级价、批发或促销。单规格商品显示一个输入框。存在独立规格价时仍编辑该规格价，避免覆盖商品默认价。
- 失效购物车条目隐去商品和价格，暂停结算。可手动移除或重新核对，恢复外网价后原条目可用。单独的立即购买条目失效需重新选择。新定价不追溯改写已有订单。
- X 账号使用客服入口时，由商城指引查看本账号商品、订单或联系人工。独立客服服务使用的是公开商品目录，不向它传送账号凭据和私价。

## 客户详情、支付宝与用券

- 用户管理用 X 标记区分注册身份。详情的商品单价先按 ID 读取受权限保护的用户列表，身份不明确时暂停编辑。X 客户展示实际生效的外网价和来源，未定价的规格明确标明不可见。普通客户保留原来的单价面板。
- X 客户使用支付宝支付订单、余额抵扣后的余款及单独给钱包充值，客户手续费均为零。其他客户和支付渠道沿用各自设置。客户免手续费不能当作商家零成本。
- 可填写符合规则的通用码。未填码时才按原规则匹配本人的有效历史回购券，每单一张。个人回购券不能作为通用码输入。发券、补赠和延期路径均排除 X 账号，保留既有券的原到期日、核销和退款核验。个人中心只显示可用旧券。
- 恢复了上述规则依赖的回购记录、资格与成本校验、进度查询和通知依赖。账务以主库原有记录为准。奖励任务仍需已核准的发布开关，默认本地构建不启用。没有把开关、业务数据和私有配置加入仓库。
- 本次只归档 X 相关逻辑和它所需的依赖。它不代表其他生产模块、历史发布的静态资源或第三方服务均已与主干完全对齐。以后整站部署前须另行核验现场差异，尤其是浏览器会话、渠道费率、促销和履约。不得以本次合并覆盖线上独立版本。

## 入口与边界

使用 `/join/<32 位随机串>`，旧路径 `/x` 和 `/x/` 返回 404。后端核对后返回 302 到现有 `/auth/register#x`。`#x` 只选择表单流程，单独输入无法绑定。仅通过该入口成功完成邮箱注册的新账号绑定 X 价。现有用户再次访问不改归属。普通入口、第三方登录和在其他页面重新发起的注册不会仅凭来源或 IP 自动划分。

X 链接可转发。它是渠道入口，不能判断用户国籍、所在地或是否真正来自 X。公开页面、未登录访客和搜索引擎仍可见国内价。若业务需要限制领取渠道资格，应另外确认邀请策略。

- 由系统随机源生成 24 个随机字节，按 URL 安全的 Base64 编码为 32 个字符，不含等号。完整链接只交给店主，服务端环境变量 `QZWEB_X_INVITE_SHA256` 填随机串本身的 SHA-256 小写十六进制摘要，不能包含路径或换行。摘要缺失或不符时，入口保持关闭。换新摘要并重载后，旧链接及其浏览器凭证都不能再用于发码和注册，已注册账号保持不变。
- 有效链接的 GET 在同源下设置仅限 `/api/v1/auth/x/` 的 Secure、HttpOnly、SameSite=Lax Cookie，浏览器保留 30 分钟，成功注册时清除。HEAD 不设置凭证。两次 POST 均须核对，未携带有效凭证时拒绝。浏览器过期不会让分享链接本身失效。入口和注册页不允许索引，入口禁止缓存和转发来源。网关模板对该路径关闭访问日志，应用常规请求日志隐藏随机串。不要把完整链接放进仓库、截图、站点地图或公开构建。
- 可以在独立的管理终端离线生成新链接。若仍使用已经生成的候选链接，则直接使用与它配套的摘要，无需重新生成。

```python
import hashlib
import secrets
key = secrets.token_urlsafe(24)
print("https://www.qzweb.cloud/join/" + key)
print("QZWEB_X_INVITE_SHA256=" + hashlib.sha256(key.encode("ascii")).hexdigest())
```

- 复用现有注册开关、邮箱后缀、发码防护、验证码、密码和协议检查。新增的 POST `/api/v1/auth/x/send-verify-code` 与 `/api/v1/auth/x/register` 绑定同一个注册场景，普通验证码和 X 验证码不通用。关闭邮箱验证时 X 注册拒绝继续。
- 已登录身份由服务端验证。商品接口按账号取价，筛选后再分页，商品与文章详情响应不允许共享缓存。购物车和立即购买按账号划分。订单预览和建单均按数据库价格校验，拒绝无价、其他币种及不适用渠道。
- 后台 GET、PUT `/api/v1/admin/x-prices` 走既有鉴权和权限控制。保存仅提交改动项，数据库事务比对原价、验证商品规格归属，冲突时整批不生效，重新读取后再编辑。
- 现有迁移注册表新增独立价格表 `x_product_prices`，商品默认价对应 sku_id 为 0。新增 `users.x_pricing` 和 `email_verify_codes.x_registration`，默认均为 false，只在新建时写入。无批量改账号、零售价、库存或历史订单的操作。

## 整站发布前核对

网关模板只向现有后端转发 `/join/`。未来发布时确认 `/join/`、注册页、两条 X 接口在同一 HTTPS 主机上，网关保留 Set-Cookie、Cookie 与跳转响应头。实际网关配置、注册开关、Cloudflare 配置、可用邮箱域、后台角色权限、备份及迁移须按发布时环境核实。先确保后台填写有效价格，再分享入口。若未来回退，已存在 X 账号时不能直接切回不识别该标记的旧程序，需先阻断对应购物及结算入口，避免按国内价成交。

## 本地复核

在独立测试库和本地环境运行，避免使用生产配置。

```sh
go test -timeout 90s ./internal/modules/identity/userauth/integrationtest ./internal/modules/memberlevel/integrationtest ./internal/modules/order/application ./internal/modules/order/integrationtest/application ./internal/modules/coupon/integrationtest ./internal/modules/payment/application ./internal/modules/content/transport/http -run '^TestX'
go test -timeout 90s ./internal/app/httpserver ./internal/app/httpserver/middleware ./internal/web ./internal/architecture
```

商城和后台分别在 frontend/user 及 frontend/admin 用项目依赖运行以下命令。

```sh
node --experimental-strip-types --test tests/xPricing.test.ts
node node_modules/vue-tsc/bin/vue-tsc.js --noEmit -p tsconfig.app.json
node node_modules/vite/bin/vite.js build --configLoader runner
```
