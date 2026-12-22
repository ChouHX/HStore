# 发卡商城

**Vite + React 19 + Go + SQLite + Arco Design** 的发卡系统，对接「天启云商 商家客户 API 3.0」，
覆盖商品同步、动态定价、用户资产、游客直购、支付宝经营码 / USDT 充值、兑换码（面值码 / 商品码）、取件、会员等级与下单闭环。

前端只负责页面渲染，所有业务逻辑都在 Go 后端；`vite build` 的产物通过 `go:embed` 打进二进制，
**生产环境只需部署一个可执行文件**。

> **默认只有管理员**：首次启动只创建 `admin`（密码 `admin123`，登录后请立刻在「账号安全」改掉），
> 不再内置 demo 用户；普通用户由站点自行注册或后台创建，支持在「用户与资产」里删除。

> **零配置文件**：项目没有 `.env`。上游 AppID / 密钥、定价规则、兑换码、Bybit、支付宝经营码等
> 全部在「管理后台」维护（写入 SQLite 的 `sync_meta`）；
> 会话签名密钥首次启动随机生成并落库；WAF 放行 Cookie 由 Go 用 goja 直接执行站点挑战脚本获取，
> **不需要浏览器、不需要 Node、不需要人工填 Cookie**。
> 仅剩的运行时变量只有 `PORT` / `FAKA_ADDR` / `FAKA_DB_PATH` / `FAKA_PG_DSN`（都有合理默认值）。

## 技术栈

| 层 | 选型 |
| --- | --- |
| 前端 | **Vite 7 + React 19 + React Router 7**（纯 SPA，无 SSR） |
| 后端 | **Go 1.23**（`backend/`，`net/http` + 纯 Go SQLite，无 cgo） |
| UI | **Arco Design**（`@arco-design/web-react`）+ Tailwind CSS 4（`@tailwindcss/vite`） |
| 数据库 | SQLite（`modernc.org/sqlite`，WAL 模式）默认；设 `FAKA_PG_DSN` 切 PostgreSQL（Supabase 或自建） |
| 部署 | 前端产物 `go:embed` 进二进制，单文件运行 |
| 对接 | 天启云商开放平台 API 3.0（MD5 签名）、支付宝 OpenAPI v3（RSA-SHA256）、Bybit 子账户、IMAP / Graph 邮箱取件 |

## 快速开始

```bash
npm install

npm run dev          # 一键启动：Go 后端(3001) + Vite 前端(3000)
# Windows 也可直接双击 dev.cmd；macOS / Linux / Git Bash 用 ./dev.sh
```

打开 http://localhost:3000 。开发时 Vite 把 `/api/*` 代理到 Go 服务（`GO_API_ORIGIN`，
启动脚本会按实际后端端口自动注入）；生产环境由 Go 同源托管，不存在跨域问题。

### 常用命令

| 命令 | 作用 |
| --- | --- |
| `npm run dev` | 一键启动前后端（推荐） |
| `npm run dev:web` | 只启动 Vite（后端需另起） |
| `npm run dev:api` | 只启动 Go 后端 |
| `npm run dev -- --bin` | 用已编译二进制启动后端（跳过 `go run` 编译） |
| `npm run dev -- -w 4000 -a 4001` | 自定义前端 / 后端端口 |
| `npm run build` | 构建前端 → `backend/web/dist` |
| `npm run build:api` | 编译 `backend/bin/hstore-server[.exe]`（已内嵌前端） |
| `npm run build:all` | 先构建前端，再编译后端（**推荐的生产构建**） |
| `npm run typecheck` | `tsc --noEmit` |

启动脚本行为：自动创建 `data/` 目录、统一注入 `FAKA_DB_PATH`、等后端健康检查通过后再起前端、
`[api] / [web]` 彩色日志前缀、Ctrl+C 整组停止。
后端端口被占用时会明确报错而不是静默换端口（避免两个进程同时写同一个 SQLite）。

### 生产部署

```bash
npm run build:all
./backend/bin/hstore-server        # 或 hstore-server.exe
```

启动后访问 `http://127.0.0.1:3001` 即为完整站点（页面 + API 同源）。
静态资源走 `Cache-Control: immutable`，未命中的路径回退 `index.html`（SPA history 路由）。

| 账号 | 密码 | 角色 | 入口 |
| --- | --- | --- | --- |
| `admin` | `admin123` | 管理员 | `/admin/overview` |

### PostgreSQL（可选）

默认用内置 SQLite（单文件，零配置）。高并发写入时 SQLite 只有一个写者，
会出现 `database is locked`；此时可设 `FAKA_PG_DSN` 切到 PostgreSQL：

```bash
# Supabase（6543 是 transaction pooler，程序会自动加 simple_protocol）
FAKA_PG_DSN='postgresql://postgres.<ref>:<password>@aws-1-<region>.pooler.supabase.com:6543/postgres'

# 自建 PostgreSQL
FAKA_PG_DSN='postgresql://user:pass@host:5432/dbname?sslmode=disable'
```

密码里的 `@` 等特殊字符要 URL 编码（`@` → `%40`）。留空则继续用 SQLite。
表结构在首次启动时自动创建（与 SQLite 同一套 schema 的 PG 版本）。

**从 SQLite 迁数据**（在能同时访问两边的地方执行）：

```bash
cd backend
go run ./cmd/sqlite2pg -sqlite /path/to/faka.db -pg "$FAKA_PG_DSN"
```

工具会先建好 PG 表结构，再清空并整库灌入 SQLite 数据（26 张表），最后把
自增序列 `setval` 到当前最大值。重复执行等价于「以 SQLite 为准重新覆盖」。

### Docker 一键部署（GHCR）

推送到 `main` 后，GitHub Actions 会执行测试并构建多架构镜像，推送到：

```text
ghcr.io/chouhx/hstore:latest
ghcr.io/chouhx/hstore:main
ghcr.io/chouhx/hstore:sha-<commit>
```

服务器只需 Docker 与 Compose v2：

```bash
# 首次启动
docker compose pull
docker compose up -d

# 后续更新
docker compose pull
docker compose up -d
```

默认映射 `3001:3001`，数据保存在 `hstore-data` 卷（容器内 `/data/faka.db`）。
修改端口：`HSTORE_PORT=8080 docker compose up -d`。
公网部署请立即修改默认管理员密码，并在前面加 HTTPS 反向代理。
固定版本：`HSTORE_IMAGE=ghcr.io/chouhx/hstore:sha-xxxxxxx docker compose up -d`。

查看日志与健康状态：

```bash
docker compose logs -f app
docker compose ps
```

如果 GHCR 包被设为私有，先登录再拉取：

```bash
echo "$GHCR_TOKEN" | docker login ghcr.io -u ChouHX --password-stdin
```

## 界面

- **商城 `/`**：简洁顶栏（头像下拉点击展开；移动端新增「公告」按钮）+ **Hero 区（轮播图；公告卡片桌面显示，移动端收进公告抽屉）** + **板块以无边框列表展示**（图片/名称/件数，名称自动去掉括号说明、不截断，点击切换）+ **商品分类（桌面为左侧边栏、移动端为抽屉，抽屉标题带板块名，均带分类图片）** + **Header 全局搜索（跨板块）**/排序 + 商品网格（**商品按需加载（接口分页）、有货优先、默认按名称排序、价格去除多余 0**）；
  右上角图标可切换 **列表 / 一列两个 / 一列四个** 布局；卡片展示**库存**，缺货置灰；窄屏子分类转为下拉。
- **个人中心 `/account`**：Arco `Layout` 侧边栏 + Header + 内容区；「概览」已合并充值/兑换入口，分为「在线充值」「兑换码」两个 Tab，在线充值确认后在当前页弹窗展示二维码，另有我的订单、余额明细、账号安全（改密码）。
- **微软取件 `/pickup`（公开页，无需登录）**：独立于个人中心的全屏页面，输入兑换码（未登录）或兑换码/订单号（已登录）
  直接打开邮箱；登录后下方还会自动列出**我的所有可取出邮箱**。商城顶栏常驻「微软取件」入口（未登录也显示）。
- **管理后台 `/admin`**：侧边栏 + Header + 内容区；默认「数据概览」（KPI + 商品分布 + 最近充值订单）。移动端侧边栏收起为**抽屉**，由 Header 左侧按钮展开，仅保留一个 Header。
- 列表统一使用 Arco `Table`（服务端分页）、`Input.Search`/`Select` 筛选、`Modal` 弹窗、`Popconfirm` 删除确认、`Message` 提示。
- **订单**：列表分页展示，点击「查看详情」打开抽屉查看卡券与状态；详情支持**下载 TXT（一行一个卡券，卡号----密码）**，避免数据过多无法展示。

## 功能模块

### 1. 订单发货同步
- 后台每 5 秒扫描待发货订单，每笔至少间隔 15 秒查询、最多 2 个并发；页面关闭或服务重启后仍会继续同步，查询超时不会把订单判为失败或重新下单；
- 上游接单与实际发货分开：游客、余额、兑换码订单在完成前持续更新，前台显示 Loading 和已等待时间；
- 缺货退款、取消会同步为发货失败或取消，用户页面不展示供应商信息；原始状态与原因保留在后台；
- 缺货且没有发出卡券时，普通余额订单会在事务内将订单实付金额退回买家余额并记入账本，重复同步不会重复退款；已部分发卡的订单不会整单退款；
- 支付宝、USDT、兑换码订单不会因供货退款而伪装成买家已退款；前台提示联系客服，按原收款渠道处理退款或换货；
- 确认缺货后会把管理员通知写入持久队列，按系统设置里的告警邮箱和 SMTP / Resend 配置发送邮件；发信任务独立运行，失败至少间隔一分钟重试，已成功的收件人不会因其他收件人失败而再次收到通知；
- 仅保留内部补偿 `refundConsume`（上游下单失败自动退回已扣余额）。

### 2. 商品同步与定价
- **分类上架**：后台「分类上架」以树形展示全部分类与子分类，选中分类即可拉取上游商品（列表展示库存），勾选后一键上架（**只负责选择与上架，不在此编辑**）；上架后自动补全库存，编辑请到「商品与上下架」；
- **商品自定义**：也可按商品编号单独设置自定义标题 / 描述 / 图片，覆盖商城展示，不影响上游下单；
- 一键同步上游分类与商品；库存由详情接口低频并发补全并入库；
- **商品详情本地缓存**：同步商品 / 刷新库存时顺手把上游 `getDetail` 的**原始 JSON** 存进
  `products.detail_json`，商城 `/api/goods/detail` 直接读本地，命中约 **2ms**（原来每次 0.7s+，
  还要过一遍 WAF 挑战）；缓存 TTL 10 分钟，过期后**后台异步刷新**、当前请求仍返回旧缓存
  （stale-while-revalidate），只有从没同步过的新商品才会同步回源一次；
- 同步是「先删后插」，`detail_json` 会在同步前快照、插入时带回，不会因为一次同步把缓存清空；
- 商品列表新增**板块列**（并保留分类列）；**板块 / 分类 / 状态筛选图标放在表头 th 中**（Excel 式 Popover 多选：全选/半选、清空、已选/总数，选项只显示已有值）；支持**单条/批量上下架**、**本地编辑**（自定义标题/描述/图片，可清除恢复上游）、锁价与**删除本地商品**，操作写入审计日志；
- 定价引擎：`全站 / 平台 / 分类 / 单品`，公式 `成本 ± X`、`成本 × (1+Y%)`、`成本 × 倍率 ± 固定`；舍入支持 4 位 / 3 位 / 2 位四舍五入、向上、向下、取整到元；优先级 `单品 > 分类 > 平台 > 全站`；
  （小额成本默认 4 位小数，避免 0.031 × 1.1 被舍成 0.03 低于成本）
- 单品手动锁价，重算时保留。

### 3. 用户与资产
- 用户列表按 UID/手机/邮箱/昵称/状态/等级筛选，服务端分页；
- 编辑资料、冻结/解冻；
- 管理员增减余额**强制备注**，记录操作人/前后金额到审计日志；
- **不可篡改账本**：`ledger` 表触发器禁止 `UPDATE/DELETE`。

### 4. 兑换码（无批次）
- **两种码**：面值码（核销后充入余额）、商品码（关联某个商品 + 数量，核销后自动向上游下单）；
- 后台「兑换码」页可切换类型创建，商品码支持搜索商品、指定数量、批量生成；
- 表格展示**全部兑换码**，支持按状态、兑换码关键字筛选与分页；
- 导出 CSV、单码作废；
- 核销并发安全：`unused → redeeming → used` 状态机 + `redeeming_at` 锁（3 分钟未完成自动回收），
  面值码入账为单事务原子操作；
- 商品码核销复用 `PlaceOrder(payment:"code")`：不扣余额、走上游下单、订单号回写兑换码，
  订单与卡券直接复用 `orders` / `cards`，**不额外存储任何账号数据**；
- **兑换码订单同样计销售额**：兑换码通常在别的平台按售价售出，站内核销只是取件、收款不发生在站内，
  所以 `money` / `sale_money` 按「数量 × 售价」记账（仍不扣余额、不计入用户消费），
  后台销售额 / 毛利才反映真实经营情况；历史零金额的兑换码订单由启动迁移幂等补记；
- 防刷：1 分钟失败 5 次临时锁定。

### 5. 微软取件（读邮箱）
- **取件页 `/pickup` 是公开页面，不需要登录**（参考 Redeem 的取件页形态：卡密即凭证）。
  未登录：输入兑换码 `XXXX-XXXX-XXXX-XXXX` 直接取件；已登录：额外支持订单号，
  并自动列出自己所有可取出邮箱（`GET /api/mailbox/cards`）；
- 取件结果直接内嵌在页面里阅读（`MailboxPanel`），订单详情里仍用抽屉（`MailboxDrawer` 是它的薄壳）；
- **兑换码是凭证本身，不绑定用户**：后台批量生成的兑换码不记录归属，谁持有谁就能取件，
  登录与否、是不是当初核销的那个人都不影响（与 Redeem 的卡密模型一致）；
  输入时会自动规整（大小写、有无 `-` 都认）；
- **订单号仍然校验归属**：订单号来自上游、可被枚举，必须登录且是订单所有者；
  匿名使用订单号会被拒。匿名调用另按 IP 限流（1 分钟 12 次，超出 429）；
- 订单详情里含 `@` 的卡券同样有「取件」按钮，兑换商品码成功后也会直接给出取件入口；
- 卡券若是「邮箱----密码[----refresh_token]」格式，即可打开邮箱，
  浏览收件箱 / 垃圾箱并阅读邮件正文（正文在沙箱 iframe 中渲染）；
- 后端 `backend/internal/mail` 从同级 `Redeem` 项目移植：有 `refresh_token` 走 OAuth（XOAUTH2 + 自动刷新），
  只有邮箱密码时用 IMAP `LOGIN`；Outlook 走 IMAP，微软 Graph 作为备选通道；
- **邮件服务参数全部内置**（与 Redeem 一致），后台无需任何配置：ClientID、Token 地址、IMAP 服务器
  （`outlook.office365.com:993`）、收件箱 / 垃圾箱目录名都写在 `internal/service/mailbox.go`。
  接入非 Outlook 租户时用环境变量覆盖即可：`IMAP_SERVER` / `IMAP_PORT` / `MAIL_CLIENT_ID` / `MAIL_TOKEN_URL`。

### 6. 加密充值（USDT / Bybit 子账户地址池）
- 管理后台「支付设置 → USDT 设置」：只放 Bybit API 配置、汇率/最小金额/默认链、子账户地址池，
  卡片 header 上有「检查进行中订单」；充值订单在「订单管理」页统一查看；
- 用户按 **CNY** 输入金额，并**自选链路**；最小 **2 USDT（约 ¥14.4）**，订单 **30 分钟**有效；汇率默认 `1 USDT = 7.2 CNY`（可改）；
  支持 4 条链，与 Bybit 的 `chain` 代号一一对应：**TRON（`TRX`，TRC20）/ BSC（`BSC`，BEP20）/ Arbitrum One（`ARBI`，USDT0）/ Polygon PoS（`MATIC`，USDT0）**。
  注意 Bybit 的 `chainType` 参数必须传这几个短代号，传展示名（如 `Polygon PoS`）会返回 `131001`；
- **地址池**：多个 Bybit 子账户作为并发槽位（当前 4 个），每个子账户维护 **1 条 TRON 地址 + 1 条 EVM 地址**，
  其中 EVM 地址被 BSC / Arbitrum One / Polygon PoS 共用（Bybit 侧本来就是同一个地址）；下单时按所选链事务内原子占用，完成后自动释放；
  Arbitrum One 与 Polygon PoS 确认较慢（各 5~10 分钟），前端会提示；
- **唯一精确金额**：在申请金额上加 0.0001–0.0099 的随机尾数，必须精确转账；匹配时校验 链 + 地址 + 金额 + txID；
- **自动到账**：Go 服务内置每 30 秒轮询 Bybit 子账户充值记录（`cmd/server` 的 `cryptoLoop`），
  也支持外部 cron `/api/crypto/cron`；前端不再包含任何轮询逻辑，避免重复结算；
- 后台可手动「检查订单」或「模拟到账（测试）」；订单过期自动释放地址并标记 expired；
- 入账复用不可篡改账本（`ledger`，类型 recharge，单号 `crypto-<id>`）。

### 7. 游客直接购买（支付宝 / USDT）
- **下单必填联系方式**（手机 / 邮箱 / QQ）：存进 `orders.contact` 与 `guest_purchases.contact`，
  买家丢了页面也能凭它找回订单；已登录用户会预填上次填过的或账号里的手机号 / 邮箱；
- 未注册用户可在商品弹窗直接选择支付宝或 USDT 支付，无需登录；
- 支付宝按商品售价支付，**不做 1–99 分加价**，只做「不足 1 分向上取整」
  （0.064 → 0.07，`service.ceilToCents`；不能直接用 `math.Ceil`，否则 0.06×100 的浮点误差会多收 1 分）；
  USDT 按汇率换算并生成唯一到账金额，且**单笔至少 1 USDT**：
  单价太低时自动把购买数量提上去（`service.MinUsdtCountForGuest`，¥6 单价 / 7.2 汇率 → 至少 2 件），
  弹窗会提示「已自动调整数量」；
- 创建游客订单时生成隔离的临时账户和订单凭证 token，支付到账后自动向上游下单发货；
- 游客订单不写入正式用户列表，也不计入用户数量统计；
- 支付成功后卡密直接显示在当前弹窗，凭证保存在浏览器，重新打开同一商品即可继续查看；
- 游客订单后台可见，销售统计计入「用户/游客」真实订单；
- 统一后台轮询会在支付确认后自动处理履约；页面轮询只在后台触发一次同步（带 45s 超时、
  同一单去重），HTTP 请求立刻返回当前状态，避免轮询堆积把页面卡死；
- 支付页可单独打开：`/g/<token>`，关掉购买弹窗后仍能继续扫码 / 查看卡密。

### 7.1 订单查询（公开页 `/orders`）
- 游客无需登录，凭**订单号**或**下单时的联系方式**查订单，两者都支持；
- 联系方式按精确匹配（邮箱忽略大小写）；游客未发货的订单也会列出来，可点「去支付」跳 `/g/<token>`；
- 列表每页 10 笔、卡片式展示；点「查看详情」打开抽屉看卡密；
- 详情需要**订单号 + 联系方式**双重匹配（`GET /api/orders/query/detail`），
  避免订单号被枚举后直接拿到卡密；
- 本机保存：下单成功后把订单号写进 `localStorage`（`hstore:orders`，最多 50 条），
  进入查询页自动按这些订单号回填列表；联系方式单独存 `hstore:last-contact` 用于预填；
- 查询接口按 IP 限流 60 次/分钟（`allowQuery`）。

### 8. 支付宝经营码充值（原生）
- 管理后台「支付设置 → 支付宝经营码」维护 App ID、应用私钥、支付宝公钥、经营码链接、金额区间与查账参数；
  该页只做配置，**没有内嵌 Tab**：「查看流水」「处理过期订单」直接放在配置卡片的 header 里，
  流水用弹窗查看（待匹配 + 全部流水 + 手工关联）；
- 用户按 **CNY** 下单后打开本项目的 `/pay/<token>` 收银台，页面展示经营码二维码与**唯一应付金额**；
- 后端按支付宝 OpenAPI v3 规范做 **RSA-SHA256 应用签名**，校验响应签名后调用账务明细查询；
- **金额分配**：在申请金额上增加 1–99 分尾数，并用金额槽保证同一时间不重复；订单结束后按冷却时间释放，降低迟付串单概率；
- **自动确认**：按 `金额 + 付款时间落在订单有效窗口内` 匹配唯一待支付订单，匹配成功后只入账一次；
- **查账频率自适应**：有待支付订单时使用活跃间隔（默认 8 秒），空闲时使用常规间隔（默认 60 秒），并保留安全延迟与 2 分钟重叠窗口；
- **异常处理**：未匹配、金额不符或存在多候选的流水保留在管理后台「待匹配流水」，可人工关联订单；
- 支持关闭未支付订单、手动立即查账、重新匹配、查看全部支付宝流水；
- 入账复用不可篡改账本（`ledger`，类型 recharge，单号 `alipay-<id>`）。

**支付宝侧准备：** 在支付宝开放平台创建应用，开通「账务明细查询」权限，上传应用公钥，获取应用私钥与支付宝公钥；
再把支付宝收钱码/经营码的 `https://qr.alipay.com/...` 链接填入后台。当前实现使用**公钥模式**（App ID +
应用私钥 + 支付宝公钥）。经营码是静态码，系统仍按金额与时间推断归属，不是支付宝官方逐单支付凭证，
极晚付款或金额错付需要人工核对。

### 8.1 订单管理（`/admin/orders`）
- 支付宝经营码订单与 USDT 链上订单**合并成一张表**（按创建时间倒序）；
- **类型区分充值 / 购物**：由 `guest_purchases` 反查支付订单 ID 得到（`store.GuestPaymentIDs`），
  购物 = 游客直购单，充值 = 余额充值单；
- 顶部筛选：类型（充值 / 购物）、渠道（支付宝 / USDT）、状态（等待 / 已到账 / 过期 / 关闭 / 取消 / 争议）、
  关键字（订单号 / UID / 用户名 / TXID）；每页 10 条，可改每页条数；
- 订单号、用户、TXID 超长时省略号截断（hover 看全量），不换行；
- 行内操作收进**固定在右侧的「操作」下拉菜单**（列不随横向滚动跑掉）：
  **详情**（弹窗看完整字段：支付宝订单号 / 匹配方式 / 收银台链接 / 收款地址 / TXID）；
  支付宝另有打开收银台、关闭未支付单；USDT 另有检查订单、模拟到账（测试）；
  **删除订单**（二次确认）用于清理测试数据，只对未到账订单开放——已到账的订单已记账、
  已加过余额，删除会让账目对不上，所以菜单项置灰并标注「已到账，不可删」；
  删除时一并释放该订单占用的金额槽 / 地址池槽位，并清掉指向它的未履约游客直购记录；
- 支付设置页只有顶部一个「支付宝设置 / USDT 设置」分段切换，没有内嵌 Tab。

### 8.2 账号安全（改密码）
- 个人中心「账号安全」`/account/security`：输入原密码 + 新密码（≥6 位）即可自助修改，
  接口 `POST /api/me/password`，会校验原密码、拒绝与原密码相同、写审计日志；
- 管理员在「用户与资产 → 管理」弹窗里可以直接**重置**用户密码（无需原密码，写审计日志），
  接口 `POST /api/admin/users {action:"setPassword"}`。

### 9. 会员等级
- 后台自定义等级（名称/门槛/折扣率）已并入「用户与资产」页面，通过「会员等级」按钮在弹窗中管理（新增/编辑/删除）；
- 自动升级以「累计实际已消费」为准，订单结算完成才累加；
- 人工指定 + 锁定等级，锁定后不再自动变更。

### 10. 上游对接与 WAF（纯 Go）
- 上游域名前挂了阿里云 ESA/WAF，未带 Cookie 时返回一段 JS 挑战页。`internal/upstream/waf.go`
  用 **goja** 在进程内执行挑战脚本（垫了 `document` / `location` / `navigator` / `storage` /
  `atob` / `setTimeout` 等最小 DOM 环境），直接从脚本写回的 `document.cookie` 里取出放行 Cookie；
- 触发时机全自动：Cookie 为空时先取一次；请求返回非 JSON（被判为挑战）时再取一次并重放；
  取到后写回 `sync_meta`，后台「系统设置」可看到时间与预览，也可点「刷新 Cookie」手动触发；
- 并发去重（`RefreshWafCookieOnce`）：同时有多个请求需要刷新时只跑一次脚本，其余等待同一个结果；
- 整条链路（签名 → Cookie → 解析 → 下单）都在 Go 里，**无需浏览器 / Node / 人工粘贴 Cookie**，
  实测刷新一次约 1 秒；
- 因为每次回源都要过 WAF，**商品详情一律走本地缓存**（`internal/upstream/detail_cache.go`）：
  缓存存原始 JSON 而不是解析后的结构体，这样上游新增字段（`goodsDescribe` / `goodsDetail` /
  `buyNotice` / `rechargeTemplates` / `goodsTags` …）不会再被漏声明的结构体吃掉。

## 目录结构

```
index.html                       Vite 入口
vite.config.ts                   别名 @、/api 代理、产物输出到 backend/web/dist
src/
  main.tsx                       挂载 React（Arco CSS + Tailwind）
  App.tsx                        路由表（商城 / 登录 / 取件 / 个人中心 / 管理后台）
  layouts/AccountLayout.tsx      个人中心布局 + 登录守卫
  layouts/AdminLayout.tsx        管理后台布局 + 管理员守卫
  pages/HomePage.tsx             商城（拉 /api/store/home）
  pages/LoginPage.tsx            登录（Arco Form）
  pages/PickupPage.tsx           取件（公开页，无需登录）
  pages/CheckoutPage.tsx         支付宝经营码收银台（公开页）
  hooks/useSession.ts            /api/auth/me 缓存 + 失效
  components/PageLoading.tsx     全屏加载占位
  styles/globals.css             Tailwind + 全局样式
components/
  layout/DashboardShell.tsx      Arco Layout 侧边栏 + Header + 内容
  store/                         StoreHeader / HeroSection / PopupAnnouncement
  admin/*Section.tsx             后台模块（Arco Table + Modal + Message）
  account/*Section.tsx           个人中心模块
  MailboxPanel.tsx               邮箱阅读器（列表 + 正文沙箱 iframe）
  MailboxDrawer.tsx              MailboxPanel 的抽屉壳（订单详情用）
  ProductBrowser.tsx PurchaseModal.tsx OrdersPanel.tsx
lib/
  api-types.ts                   与 Go JSON 对齐的展示类型（纯类型）
  types.ts format.ts status.ts platform.ts site.ts pagination.ts

backend/                         Go 后端（模块 hstore/backend）
  cmd/server/main.go             入口：PORT / FAKA_ADDR / FAKA_DB_PATH，内置加密轮询 + 静态托管
  internal/db/                   建表、迁移、seed、scrypt、会话签名
  internal/store/                products / pricing / users / orders / redeem / crypto / alipay
  internal/upstream/             天启客户端、goja 执行 WAF 挑战、Bybit
  internal/alipayv3/             支付宝 OpenAPI v3 签名、账单查询、响应验签
  internal/service/              共用下单、游客直购、兑换、取件、支付宝查账与匹配、演示数据
  internal/httpapi/              全部 API 路由与处理器（含游客直购）
  internal/mail/                 IMAP / Graph 取件引擎（移植自 Redeem 项目）
  web/embed.go                   go:embed 前端产物
  web/dist/                      vite build 输出（assets 已 gitignore）
  bin/                           编译产物（已 gitignore）

Dockerfile                       多阶段构建（Node 构建前端 + Go 编译 + Alpine 运行）
docker-compose.yml               直接拉取 GHCR 镜像的一键启动配置
.github/workflows/ci.yml         Web / Go 校验 + 多架构镜像构建与推送
scripts/
  dev-all.mjs                    一键启动前后端（dev.cmd / dev.sh 的入口）
  build-api.mjs                  跨平台编译 Go 后端
  patch-arco.mjs                 React 19 兼容补丁

dev.cmd / dev.sh                 Windows / macOS·Linux 一键启动快捷方式
```

## React 19 兼容

Arco Design 与 React 19 存在两处不兼容，项目通过 `scripts/patch-arco.mjs` 在 `postinstall` 时自动修补（幂等）：

1. 读取 `element.ref` 报错 → 改为读取 `props.ref`（`callbackOriginRef` / `Trigger` / `AutoComplete`）；
2. `CopyReactDOM.render is not a function` → React 19 的 `react-dom` 不再导出 `createRoot`，补丁改为从 `react-dom/client` 获取。

## 数据表

`categories` `products` `orders` `cards` `users` `ledger` `audit_logs`
`pricing_rules` `levels` `redeem_codes` `redeem_failures` `sync_meta`
`bybit_pool` `crypto_orders` `alipay_orders` `alipay_amount_slots` `alipay_ledger_entries` `alipay_scan_state` `guest_purchases` `announcements`

## 已验证

- 商城：40 张商品卡展示库存、缺货置灰，无质保标签；
- 后台：Arco Table 分页、筛选、批量上下架、锁价、定价规则弹窗、等级弹窗；
- 兑换码：直接生成、全部券码列表 + 状态/关键字筛选、导出、单码作废；
- 核销：成功 +¥5，重复核销被拒，按码筛选可定位核销用户；
- 个人中心：概览已合并充值/兑换，订单、余额明细分页正常；
- 管理后台：数据概览展示商品分布与最近充值订单；商品同步页支持库存列与同步中状态；
- 订单：列表分页 + 查看详情抽屉（卡券、状态、刷新、下载 TXT）正常；
- 购买弹窗：展示上游「商品简介 / 商品详情 HTML / 购买须知 / 充值模板表单」，详情来自本地缓存；
- 加密充值：Bybit 只读 API 验证通过；4 条链（TRX / BSC / ARBI / MATIC）地址均获取成功；
- 地址池：并发下单成功、超出槽位返回“通道繁忙”；模拟到账后自动释放槽位；
- 唯一金额：`2.5062` / `3.0028` / `4.0089`，无重复；过期订单自动释放并标记 expired；
- 支付宝经营码：OpenAPI v3 签名/验签、经营码收银台、金额分配、查账匹配、人工关联、未支付关闭均验证；
- CNY 下单：按所选链计算应付 USDT，到账按汇率折算；
- 链路自选：用户页可切换 4 条链并展示对应地址与网络名；后台地址池显示 TRON 地址 + EVM 地址，订单页显示网络名而非内部代号；
- 入账：账本记录 `crypto-1/2/3`，余额按 `USDT × 汇率` 正确增加；
- 用户页：地址、精确金额、二维码、倒计时正常；后台配置/地址池/订单页正常；
- 商城搜索：Header 全局搜索（跨板块），搜索时隐藏板块与分类；移动端搜索图标打开弹窗；
- 订单表格：去掉强制最小宽度，宽屏不再出现多余横向滚动条；窄屏自适应压缩，无横向溢出；
- 后台商品：表头筛选生效——板块（4 项）/分类（20 项）/状态（仅显示已有值）均为多选 Popover，含全选/清空；新增板块列；分类筛选按子分类过滤（如 dir 500 → 1 件），板块+状态组合筛选正常；
- 分类：空分类自动隐藏（Google 板块 8 个子分类 → 显示 7 个 + 全部商品）；板块/分类均为无边框列表，名称不截断；
- 子分类：左侧边栏点击可筛选（40 → 2 条），移动端为下拉；
- 布局切换：4 列 → 列表(1) → 2 列 → 4 列，图标按钮生效；
- 定价：小额成本 0.031 → 0.0341（4 位舍入）；指定平台规则仅影响该平台商品；
- 移动端：侧边栏为抽屉、仅一个 Header，菜单点击跳转后自动关闭；
- 商城头像下拉为点击展开，含订单/充值/个人中心等入口；
- 商品自定义：按编号设置标题/描述后商城即时生效；
- Hero：轮播 3 屏 + 公告 4 条正常展示；
- React 19：控制台无 `element.ref` 报错。
