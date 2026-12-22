package db

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/scrypt"
	_ "modernc.org/sqlite"
)

var (
	once sync.Once
	conn *sql.DB
	err  error
)

// DBPath 返回数据库文件路径（FAKA_DB_PATH 优先，其次 ./data/faka.db）。
func DBPath() string {
	if p := os.Getenv("FAKA_DB_PATH"); p != "" {
		return p
	}
	return filepath.Join("data", "faka.db")
}

// DBLabel 返回给日志用的数据库标识。
// PG 模式下只显示 host:port/dbname，绝不带账号密码。
func DBLabel() string {
	if !IsPostgres() {
		return DBPath()
	}
	if u, err := url.Parse(PGDSN()); err == nil && u.Host != "" {
		return "PostgreSQL " + u.Host + strings.TrimSuffix(u.Path, "/")
	}
	return "PostgreSQL"
}

// PGDSN 返回 PostgreSQL 连接串（环境变量 FAKA_PG_DSN）。
//
// 留空则用内置 SQLite（默认）。填写后整站切到 PostgreSQL：
//   - Supabase：postgresql://postgres.<ref>:<pwd>@aws-1-<region>.pooler.supabase.com:6543/postgres
//   - 自建 PG：postgresql://user:pwd@host:5432/dbname
func PGDSN() string { return strings.TrimSpace(os.Getenv("FAKA_PG_DSN")) }

// IsPostgres 当前是否跑在 PostgreSQL 上。
func IsPostgres() bool { return PGDSN() != "" }

// normalizePGDSN 补上 PostgreSQL 需要的连接参数。
//
// Supabase 的 6543 是 transaction pooler（pgbouncer）：不支持 prepared
// statement 缓存，必须走 simple protocol，否则会报
// "prepared statement already exists"。自建 PG 不需要这个。
// NormalizePGDSN 供外部（如迁移工具）复用同一套 DSN 规整逻辑。
func NormalizePGDSN(dsn string) string { return normalizePGDSN(dsn) }

func normalizePGDSN(dsn string) string {
	low := strings.ToLower(dsn)
	isPooler := strings.Contains(low, "pooler.supabase.com") || strings.Contains(dsn, ":6543")
	if isPooler && !strings.Contains(low, "default_query_exec_mode") {
		sep := "?"
		if strings.Contains(dsn, "?") {
			sep = "&"
		}
		dsn += sep + "default_query_exec_mode=simple_protocol"
	}
	return dsn
}

// ResetForTest 在 PG 测试模式下清空 public schema。
//
// 各测试包（store / service / httpapi / db）共享同一个 PG database，
// 而 SQLite 模式下每个包有独立临时文件。不清空的话，跨包数据会互相
// 污染（例如重复的 goods_id 触发 products_pkey 冲突）。
func ResetForTest() {
	if !IsPostgres() {
		return
	}
	registerPGDriver()
	c, err := sql.Open("pgxq", normalizePGDSN(PGDSN()))
	if err != nil {
		return
	}
	defer c.Close()
	_, _ = c.Exec("DROP SCHEMA public CASCADE; CREATE SCHEMA public;")
}

// Open 打开（并初始化）数据库，进程内单例。
//
// 配置了 FAKA_PG_DSN 就走 PostgreSQL，否则走内置 SQLite。
func Open() (*sql.DB, error) {
	once.Do(func() {
		if dsn := PGDSN(); dsn != "" {
			openPostgres(dsn)
			return
		}
		openSQLite()
	})
	return conn, err
}

func openSQLite() {
	path := DBPath()
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	dsn := "file:" + filepath.ToSlash(path) +
		"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=foreign_keys(ON)"
	conn, err = sql.Open("sqlite", dsn)
	if err != nil {
		return
	}
	// WAL 允许多读一写：给 4 个连接，避免「一条连接被卡住 → 整站所有接口全挂」。
	// 之前是 1，一旦某次请求把连接占住不放（网络/驱动异常），全站 DB 调用会永久排队。
	// 写并发靠 busy_timeout(10000) 串行化，不会出现写冲突报错。
	conn.SetMaxOpenConns(4)
	conn.SetMaxIdleConns(4)
	conn.SetConnMaxLifetime(30 * time.Minute)
	finishOpen()
}

func openPostgres(dsn string) {
	registerPGDriver()
	conn, err = sql.Open("pgxq", normalizePGDSN(dsn))
	if err != nil {
		return
	}
	// PG 是真并发：多个写者互不阻塞，连接数可以放开些。
	conn.SetMaxOpenConns(20)
	conn.SetMaxIdleConns(8)
	conn.SetConnMaxLifetime(30 * time.Minute)
	finishOpen()
}

// finishOpen 是所有驱动共用的初始化收尾。
func finishOpen() {
	if err != nil {
		return
	}
	if err = conn.Ping(); err != nil {
		return
	}
	if err = createTables(conn); err != nil {
		return
	}
	if err = migrate(conn); err != nil {
		return
	}
	if err = seed(conn); err != nil {
		return
	}
	backfillRootCategory(conn)
}

// Close 关闭连接池。主要给测试用：Windows 上不关闭连接，临时目录删不掉。
// 注意 Open 是 sync.Once 单例，Close 之后不能再 Open。
func Close() error {
	if conn == nil {
		return nil
	}
	return conn.Close()
}

// Must 打开数据库，失败直接 panic。
func Must() *sql.DB {
	c, e := Open()
	if e != nil {
		panic(e)
	}
	return c
}

const schema = `
CREATE TABLE IF NOT EXISTS categories (
  id         INTEGER PRIMARY KEY,
  name       TEXT    NOT NULL,
  img        TEXT    NOT NULL DEFAULT '',
  parent_id  INTEGER,
  platform   TEXT    NOT NULL DEFAULT 'other',
  updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS products (
  goods_id     INTEGER PRIMARY KEY,
  name         TEXT    NOT NULL,
  face_value   REAL    NOT NULL DEFAULT 0,
  sales_price  REAL    NOT NULL DEFAULT 0,
  goods_type   INTEGER NOT NULL DEFAULT 1,
  warranty_days INTEGER NOT NULL DEFAULT 0,
  status       INTEGER NOT NULL DEFAULT 1,
  multiple     INTEGER NOT NULL DEFAULT 1,
  is_repeat    INTEGER NOT NULL DEFAULT 0,
  is_ref_order INTEGER NOT NULL DEFAULT 0,
  is_ref_money INTEGER NOT NULL DEFAULT 0,
  sku_type     INTEGER NOT NULL DEFAULT 0,
  img_url      TEXT    NOT NULL DEFAULT '',
  dir_ids      TEXT    NOT NULL DEFAULT '[]',
  platform     TEXT    NOT NULL DEFAULT 'other',
  updated_at   INTEGER NOT NULL,
  stock_count  INTEGER NOT NULL DEFAULT -1,
  custom_name  TEXT,
  custom_desc  TEXT,
  custom_img   TEXT,
  root_category_id INTEGER,
  stock_synced_at INTEGER NOT NULL DEFAULT 0,
  detail_json  TEXT    NOT NULL DEFAULT '',
  detail_synced_at INTEGER NOT NULL DEFAULT 0,
  fulfillment TEXT NOT NULL DEFAULT 'upstream',
  fallback_goods_id INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS orders (
  order_number TEXT PRIMARY KEY,
  outer_number TEXT NOT NULL DEFAULT '',
  goods_id     INTEGER NOT NULL,
  goods_name   TEXT NOT NULL DEFAULT '',
  count        INTEGER NOT NULL DEFAULT 0,
  money        REAL NOT NULL DEFAULT 0,
  status       INTEGER NOT NULL DEFAULT 1,
  result       TEXT NOT NULL DEFAULT '',
  ret_money    INTEGER NOT NULL DEFAULT 0,
  platform     TEXT NOT NULL DEFAULT 'other',
  upstream_order_no TEXT NOT NULL DEFAULT '',
  created_at   INTEGER NOT NULL,
  updated_at   INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS order_notifications (
  order_number TEXT NOT NULL,
  kind         TEXT NOT NULL,
  status       TEXT NOT NULL DEFAULT 'pending',
  attempts     INTEGER NOT NULL DEFAULT 0,
  last_error   TEXT NOT NULL DEFAULT '',
  created_at   INTEGER NOT NULL,
  updated_at   INTEGER NOT NULL,
  sent_at      INTEGER,
  sent_recipients TEXT NOT NULL DEFAULT '[]',
  PRIMARY KEY (order_number, kind)
);

CREATE TABLE IF NOT EXISTS cards (
  card_id        TEXT PRIMARY KEY,
  order_number   TEXT NOT NULL,
  card_no        TEXT NOT NULL DEFAULT '',
  card_pwd       TEXT NOT NULL DEFAULT '',
  status         INTEGER NOT NULL DEFAULT 0,
  cancel_request INTEGER NOT NULL DEFAULT 0,
  result         TEXT NOT NULL DEFAULT '',
  created_at     INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS users (
  uid          INTEGER PRIMARY KEY AUTOINCREMENT,
  username     TEXT NOT NULL UNIQUE,
  nickname     TEXT NOT NULL DEFAULT '',
  password     TEXT NOT NULL DEFAULT '',
  phone        TEXT NOT NULL DEFAULT '',
  email        TEXT NOT NULL DEFAULT '',
  role         TEXT NOT NULL DEFAULT 'user',
  status       TEXT NOT NULL DEFAULT 'active',
  balance      REAL NOT NULL DEFAULT 0,
  total_spent  REAL NOT NULL DEFAULT 0,
  level_id     INTEGER,
  level_locked INTEGER NOT NULL DEFAULT 0,
  created_at   INTEGER NOT NULL,
  updated_at   INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS ledger (
  id             INTEGER PRIMARY KEY AUTOINCREMENT,
  uid            INTEGER NOT NULL,
  type           TEXT NOT NULL,
  amount         REAL NOT NULL,
  balance_before REAL NOT NULL,
  balance_after  REAL NOT NULL,
  order_number   TEXT NOT NULL DEFAULT '',
  code           TEXT NOT NULL DEFAULT '',
  operator_id    INTEGER,
  remark         TEXT NOT NULL DEFAULT '',
  created_at     INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS audit_logs (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  operator_id INTEGER,
  action      TEXT NOT NULL,
  target_type TEXT NOT NULL DEFAULT '',
  target_id   TEXT NOT NULL DEFAULT '',
  before_json TEXT NOT NULL DEFAULT '',
  after_json  TEXT NOT NULL DEFAULT '',
  remark      TEXT NOT NULL DEFAULT '',
  created_at  INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS pricing_rules (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  name         TEXT NOT NULL,
  scope        TEXT NOT NULL DEFAULT 'global',
  scope_id     TEXT NOT NULL DEFAULT '',
  formula_type TEXT NOT NULL DEFAULT 'fixed_add',
  amount       REAL NOT NULL DEFAULT 0,
  percent      REAL NOT NULL DEFAULT 0,
  multiplier   REAL NOT NULL DEFAULT 1,
  fixed        REAL NOT NULL DEFAULT 0,
  rounding     TEXT NOT NULL DEFAULT 'round2',
  priority     INTEGER NOT NULL DEFAULT 0,
  enabled      INTEGER NOT NULL DEFAULT 1,
  created_at   INTEGER NOT NULL,
  updated_at   INTEGER NOT NULL
);

-- 商品阶梯折扣：满 min_count 件时按 discount 打折（在加价模板后的 final_price 基础上）。
-- 同一商品可配置多档，取满足条件的最高 min_count 那一档。
CREATE TABLE IF NOT EXISTS product_tier_discounts (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  goods_id   INTEGER NOT NULL,
  min_count  INTEGER NOT NULL,
  discount   REAL NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL,
  UNIQUE(goods_id, min_count)
);

CREATE INDEX IF NOT EXISTS idx_tier_discounts_goods ON product_tier_discounts(goods_id, min_count);

CREATE TABLE IF NOT EXISTS levels (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  name       TEXT NOT NULL,
  threshold  REAL NOT NULL DEFAULT 0,
  discount   REAL NOT NULL DEFAULT 1,
  sort       INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS redeem_batches (
  id             INTEGER PRIMARY KEY AUTOINCREMENT,
  name           TEXT NOT NULL,
  face_value     REAL NOT NULL DEFAULT 0,
  count          INTEGER NOT NULL DEFAULT 0,
  used_count     INTEGER NOT NULL DEFAULT 0,
  start_at       INTEGER,
  end_at         INTEGER,
  per_user_limit INTEGER NOT NULL DEFAULT 0,
  status         TEXT NOT NULL DEFAULT 'active',
  created_at     INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS redeem_codes (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  batch_id     INTEGER NOT NULL DEFAULT 0,
  code         TEXT NOT NULL UNIQUE,
  face_value   REAL NOT NULL DEFAULT 0,
  goods_id     INTEGER,
  goods_count  INTEGER NOT NULL DEFAULT 1,
  order_number TEXT NOT NULL DEFAULT '',
  status       TEXT NOT NULL DEFAULT 'unused',
  used_by      INTEGER,
  used_at      INTEGER,
  redeeming_at INTEGER,
  start_at     INTEGER,
  end_at       INTEGER,
  created_at   INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS redeem_failures (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  uid        INTEGER NOT NULL,
  created_at INTEGER NOT NULL
);

-- 自营库存：一行一条卡密（如邮箱账号整行），发货时不调上游
CREATE TABLE IF NOT EXISTS self_stock (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  goods_id     INTEGER NOT NULL,
  content      TEXT    NOT NULL,
  status       TEXT    NOT NULL DEFAULT 'available',
  order_number TEXT    NOT NULL DEFAULT '',
  source       TEXT    NOT NULL DEFAULT '',
  source_id    TEXT    NOT NULL DEFAULT '',
  created_at   INTEGER NOT NULL,
  sold_at      INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_self_stock_goods ON self_stock(goods_id, status);
CREATE UNIQUE INDEX IF NOT EXISTS idx_self_stock_source ON self_stock(source, source_id) WHERE source_id <> '';

CREATE TABLE IF NOT EXISTS bybit_pool (
  id               INTEGER PRIMARY KEY AUTOINCREMENT,
  sub_uid          TEXT NOT NULL UNIQUE,
  username         TEXT NOT NULL DEFAULT '',
  address          TEXT NOT NULL DEFAULT '',
  address_trx      TEXT NOT NULL DEFAULT '',
  address_bsc      TEXT NOT NULL DEFAULT '',
  chain            TEXT NOT NULL DEFAULT 'TRX',
  status           TEXT NOT NULL DEFAULT 'available',
  current_order_id INTEGER,
  reserved_until   INTEGER,
  updated_at       INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS crypto_orders (
  id             INTEGER PRIMARY KEY AUTOINCREMENT,
  uid            INTEGER NOT NULL,
  order_no       TEXT NOT NULL DEFAULT '',
  pool_id        INTEGER NOT NULL,
  sub_uid        TEXT NOT NULL,
  address        TEXT NOT NULL,
  chain          TEXT NOT NULL,
  requested_cny  REAL NOT NULL DEFAULT 0,
  requested_usdt TEXT NOT NULL,
  usdt_amount    TEXT NOT NULL,
  rate           REAL NOT NULL,
  credit_cny     REAL NOT NULL DEFAULT 0,
  status         TEXT NOT NULL DEFAULT 'waiting',
  txid           TEXT UNIQUE,
  received_usdt  TEXT,
  credited       REAL,
  expires_at     INTEGER NOT NULL,
  created_at     INTEGER NOT NULL,
  paid_at        INTEGER
);

CREATE INDEX IF NOT EXISTS idx_crypto_orders_status ON crypto_orders(status);
CREATE INDEX IF NOT EXISTS idx_crypto_orders_uid ON crypto_orders(uid);
-- order_no 的索引在 migrate() 里建：老库这张表没有该列，
-- 这里建会因列不存在而启动失败。

CREATE TABLE IF NOT EXISTS alipay_orders (
  id                 INTEGER PRIMARY KEY AUTOINCREMENT,
  uid                INTEGER NOT NULL,
  order_no           TEXT NOT NULL UNIQUE,
  checkout_hash      TEXT NOT NULL UNIQUE,
  collection_code    TEXT NOT NULL DEFAULT '',
  requested_cents    INTEGER NOT NULL,
  payable_cents      INTEGER NOT NULL,
  payment_status     TEXT NOT NULL DEFAULT 'UNPAID',
  checkout_status    TEXT NOT NULL DEFAULT 'OPEN',
  payment_basis      TEXT NOT NULL DEFAULT 'NONE',
  received_cents     INTEGER,
  alipay_order_no    TEXT NOT NULL DEFAULT '',
  ledger_entry_id    INTEGER,
  credited           REAL,
  expires_at         INTEGER NOT NULL,
  ended_at           INTEGER NOT NULL DEFAULT 0,
  cooldown_until     INTEGER NOT NULL DEFAULT 0,
  created_at         INTEGER NOT NULL,
  updated_at         INTEGER NOT NULL,
  paid_at            INTEGER,
  last_error         TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_alipay_orders_uid ON alipay_orders(uid, created_at);
CREATE INDEX IF NOT EXISTS idx_alipay_orders_payable ON alipay_orders(payable_cents);
CREATE INDEX IF NOT EXISTS idx_alipay_orders_status ON alipay_orders(payment_status, checkout_status);

CREATE TABLE IF NOT EXISTS alipay_amount_slots (
  payable_cents  INTEGER PRIMARY KEY,
  order_id       INTEGER NOT NULL,
  occupied_from  INTEGER NOT NULL,
  released_at    INTEGER,
  cooldown_until INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_alipay_slots_order ON alipay_amount_slots(order_id);

CREATE TABLE IF NOT EXISTS alipay_ledger_entries (
  id                    INTEGER PRIMARY KEY AUTOINCREMENT,
  external_event_id     TEXT NOT NULL UNIQUE,
  account_log_id        TEXT NOT NULL DEFAULT '',
  occurred_at           INTEGER NOT NULL,
  occurred_precision_ms INTEGER NOT NULL DEFAULT 1000,
  amount_cents          INTEGER NOT NULL,
  direction             TEXT NOT NULL,
  alipay_order_no       TEXT NOT NULL DEFAULT '',
  merchant_order_no     TEXT NOT NULL DEFAULT '',
  trans_memo            TEXT NOT NULL DEFAULT '',
  other_account         TEXT NOT NULL DEFAULT '',
  state                 TEXT NOT NULL DEFAULT 'UNALLOCATED',
  order_id              INTEGER,
  raw_json              TEXT NOT NULL DEFAULT '',
  created_at            INTEGER NOT NULL,
  updated_at            INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_alipay_ledger_state ON alipay_ledger_entries(state, direction);
CREATE INDEX IF NOT EXISTS idx_alipay_ledger_amount ON alipay_ledger_entries(amount_cents, occurred_at);
CREATE INDEX IF NOT EXISTS idx_alipay_ledger_order ON alipay_ledger_entries(order_id);

CREATE TABLE IF NOT EXISTS alipay_scan_state (
  id              INTEGER PRIMARY KEY CHECK (id = 1),
  cursor_at       INTEGER NOT NULL DEFAULT 0,
  last_attempt_at INTEGER NOT NULL DEFAULT 0,
  last_success_at INTEGER NOT NULL DEFAULT 0,
  last_error      TEXT NOT NULL DEFAULT '',
  last_trace_id   TEXT NOT NULL DEFAULT ''
);

INSERT OR IGNORE INTO alipay_scan_state(id) VALUES(1);


CREATE TABLE IF NOT EXISTS guest_purchases (
  id               INTEGER PRIMARY KEY AUTOINCREMENT,
  token            TEXT NOT NULL UNIQUE,
  uid              INTEGER NOT NULL,
  guest_user       INTEGER NOT NULL DEFAULT 1,
  channel          TEXT NOT NULL,
  payment_order_id INTEGER NOT NULL,
  goods_id         INTEGER NOT NULL,
  goods_name       TEXT NOT NULL DEFAULT '',
  goods_count      INTEGER NOT NULL DEFAULT 1,
  attach_json      TEXT NOT NULL DEFAULT '[]',
  amount_cny       REAL NOT NULL DEFAULT 0,
  status           TEXT NOT NULL DEFAULT 'waiting',
  upstream_order_no TEXT NOT NULL DEFAULT '',
  outer_number     TEXT NOT NULL UNIQUE,
  last_error       TEXT NOT NULL DEFAULT '',
  created_at       INTEGER NOT NULL,
  updated_at       INTEGER NOT NULL,
  paid_at          INTEGER,
  fulfilled_at     INTEGER
);

CREATE INDEX IF NOT EXISTS idx_guest_purchases_status ON guest_purchases(status, created_at);
CREATE INDEX IF NOT EXISTS idx_guest_purchases_payment ON guest_purchases(channel, payment_order_id);

CREATE TABLE IF NOT EXISTS announcements (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  type       TEXT NOT NULL DEFAULT 'normal',
  title      TEXT NOT NULL DEFAULT '',
  content    TEXT NOT NULL DEFAULT '',
  enabled    INTEGER NOT NULL DEFAULT 1,
  sort       INTEGER NOT NULL DEFAULT 0,
  created_at INTEGER NOT NULL,
  updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS sync_meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS email_codes (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  email      TEXT NOT NULL,
  code       TEXT NOT NULL,
  ip         TEXT NOT NULL DEFAULT '',
  attempts   INTEGER NOT NULL DEFAULT 0,
  consumed   INTEGER NOT NULL DEFAULT 0,
  expires_at INTEGER NOT NULL,
  created_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_email_codes_email ON email_codes(email, created_at);

CREATE TABLE IF NOT EXISTS image_cache (
  key          TEXT PRIMARY KEY,
  url          TEXT NOT NULL,
  file         TEXT NOT NULL DEFAULT '',
  content_type TEXT NOT NULL DEFAULT '',
  created_at   INTEGER NOT NULL,
  updated_at   INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_products_platform ON products(platform);
CREATE INDEX IF NOT EXISTS idx_cards_order ON cards(order_number);
CREATE INDEX IF NOT EXISTS idx_orders_created ON orders(created_at);
CREATE INDEX IF NOT EXISTS idx_ledger_uid ON ledger(uid, created_at);
CREATE INDEX IF NOT EXISTS idx_redeem_codes_batch ON redeem_codes(batch_id);
CREATE INDEX IF NOT EXISTS idx_redeem_failures ON redeem_failures(uid, created_at);
`

func createTables(db *sql.DB) error {
	if IsPostgres() {
		// 先装 SQL 兼容函数（ROUND(double,int) 等），再建表
		if _, e := db.Exec(pgInitSQL); e != nil {
			return e
		}
		_, e := db.Exec(schemaPG)
		return e
	}
	_, e := db.Exec(schema)
	return e
}

// columns 返回表的列名集合。
func columns(db *sql.DB, table string) (map[string]bool, error) {
	if IsPostgres() {
		rows, e := db.Query(
			"SELECT column_name FROM information_schema.columns WHERE table_name = $1", table)
		if e != nil {
			return nil, e
		}
		defer rows.Close()
		out := map[string]bool{}
		for rows.Next() {
			var name string
			if e := rows.Scan(&name); e != nil {
				return nil, e
			}
			out[name] = true
		}
		return out, rows.Err()
	}
	rows, e := db.Query("PRAGMA table_info(" + table + ")")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, typ string
		var notnull, pk int
		var dflt sql.NullString
		if e := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); e != nil {
			return nil, e
		}
		out[name] = true
	}
	return out, rows.Err()
}

// pgType 把 SQLite 的类型声明翻译成 PostgreSQL 的。
//
// SQLite 的 REAL 是 8 字节浮点，PG 的 REAL 是 4 字节 float4（精度会掉，
// 例如 5.84 变成 5.840000152587891）；SQLite 的 INTEGER 是 64 位，
// PG 的 INTEGER 是 32 位。所以这里统一替换。
func pgType(def string) string {
	def = strings.ReplaceAll(def, "REAL", "DOUBLE PRECISION")
	def = strings.ReplaceAll(def, "INTEGER", "BIGINT")
	return def
}

func addColumns(db *sql.DB, table string, defs [][2]string) error {
	cols, e := columns(db, table)
	if e != nil {
		return e
	}
	for _, d := range defs {
		if cols[d[0]] {
			continue
		}
		typ := d[1]
		if IsPostgres() {
			typ = pgType(typ)
		}
		if _, e := db.Exec(fmt.Sprintf("ALTER TABLE %s ADD COLUMN %s %s", table, d[0], typ)); e != nil {
			return e
		}
	}
	return nil
}

// legacyOrderNoSuffixLen 是本地单号里「加密混淆串」的长度。
// 新单号结构：HS + 12 位时间（yyMMddHHmmss，Asia/Shanghai）+ 4 位混淆串 = 18 位。
// 时间部分不加密：单号本来就要在用户界面上展示，加了时间只是让它可读；
// 真正的防护在最后 4 位带密钥的 HMAC 混淆串，没有密钥无法由旧单号推导。
const legacyOrderNoSuffixLen = 4

// legacyOrderNoAlphabet 是混淆串用的 base32 字符集（RFC4648 大写字母表），
// 20 bit → 4 个字符，去掉容易看错的 0/1/8/9 之外仍保持 32 个符号。
const legacyOrderNoAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"

// legacyOrderNoTimeLayout 是单号里的时间格式（本地时间 Asia/Shanghai）。
const legacyOrderNoTimeLayout = "060102150405"

// legacyOrderTimeZone 单号时间统一按 Asia/Shanghai 展示。
var legacyOrderTimeZone = func() *time.Location {
	if loc, e := time.LoadLocation("Asia/Shanghai"); e == nil {
		return loc
	}
	// 精简镜像（无 tzdata）时退化为东八区固定偏移，结果一致。
	return time.FixedZone("CST", 8*3600)
}()

var (
	legacyOrderKeyMu sync.Mutex
	legacyOrderKey   string
)

// legacyOrderSecret 返回历史单号混淆用的 HMAC 密钥。
//
// 单独在 sync_meta 里存一份（legacy_order_secret），首次使用时随机生成并落库：
//   - 不复用 session_secret，避免以后换会话密钥时连带影响已迁移的单号；
//   - 传 nil 表示「只读缓存」，用于 newLegacyOrderNo 这种拿不到连接的地方；
//   - 迁移入口会先用真实连接预热缓存，此时 sync_meta 早已由 createTables 建好。
func legacyOrderSecret(conn *sql.DB) string {
	legacyOrderKeyMu.Lock()
	defer legacyOrderKeyMu.Unlock()
	if legacyOrderKey != "" {
		return legacyOrderKey
	}
	key := ""
	if conn != nil {
		var v string
		if e := conn.QueryRow("SELECT value FROM sync_meta WHERE key = ?", "legacy_order_secret").Scan(&v); e == nil {
			key = v
		}
	}
	if key == "" {
		buf := make([]byte, 32)
		if _, e := rand.Read(buf); e == nil {
			key = hex.EncodeToString(buf)
		} else {
			// 极端情况下退化为进程内随机值，只影响本次启动的单号映射
			key = strconv.FormatInt(time.Now().UnixNano(), 36)
		}
		if conn != nil {
			_, _ = conn.Exec(`INSERT INTO sync_meta(key, value) VALUES(?, ?)
				ON CONFLICT(key) DO UPDATE SET value = excluded.value`, "legacy_order_secret", key)
		}
	}
	legacyOrderKey = key
	return key
}

// legacyOrderNoTime 取单号里的 12 位时间串；created_at 非法时用当前时间兜底。
func legacyOrderNoTime(createdAt int64) string {
	ms := createdAt
	// 正常 created_at 是毫秒。极小概率存在按「秒」写入的历史行，量级小于 1e12
	// 时按秒解释，避免单号里出现 1970 年。
	if ms > 0 && ms < 1e12 {
		ms *= 1000
	}
	if ms <= 0 {
		ms = time.Now().UnixMilli()
	}
	return time.UnixMilli(ms).In(legacyOrderTimeZone).Format(legacyOrderNoTimeLayout)
}

// legacyOrderNoSuffix 用 HMAC-SHA256 对旧单号做混淆，取前 20 bit 映射到 base32。
// 同一旧单号永远得到同一结果（幂等）；没有密钥则无法由旧单号反推新单号。
func legacyOrderNoSuffix(old string) string {
	mac := hmac.New(sha256.New, []byte(legacyOrderSecret(nil)))
	mac.Write([]byte("legacy-order:" + old))
	sum := mac.Sum(nil)
	// 前 20 bit：sum[0] 占 8 bit，sum[1] 占 8 bit，sum[2] 的高 4 bit 补齐。
	v := uint32(sum[0])<<12 | uint32(sum[1])<<4 | uint32(sum[2])>>4
	out := make([]byte, legacyOrderNoSuffixLen)
	for i := 0; i < legacyOrderNoSuffixLen; i++ {
		out[i] = legacyOrderNoAlphabet[(v>>uint(5*(legacyOrderNoSuffixLen-1-i)))&31]
	}
	return string(out)
}

// newLegacyOrderNo 为一条历史订单生成稳定的本地单号（18 位）。
// 时间来自订单自身的 created_at，混淆串来自带密钥的 HMAC，二者都是确定性的，
// 因此重复执行迁移得到相同单号。
// 注意：调用前必须已经通过 legacyOrderSecret(conn) 预热密钥，否则会临时生成随机密钥。
func newLegacyOrderNo(old string, createdAt int64) string {
	return "HS" + legacyOrderNoTime(createdAt) + legacyOrderNoSuffix(old)
}

// isLegacyOrderNoFormat 判断单号是否是「上一版迁移」生成的 12 位格式
// （HS + 10 位大写 hex）。这些单号完全由旧单号推导，需要重映射成新格式。
func isLegacyOrderNoFormat(no string) bool {
	if len(no) != 12 || !strings.HasPrefix(no, "HS") {
		return false
	}
	for _, c := range no[2:] {
		if !(c >= '0' && c <= '9' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}

// migrateLegacyOrderNumbers 把历史订单的「上游单号」换成本地单号。
//
// 旧版本 PlaceOrder 直接把天启返回的 orderNumber 写进 orders.order_number，
// 于是用户订单页显示的就是上游单号。这里统一修正：
//   - 旧单号归档到 upstream_order_no
//   - order_number 换成新的本地单号（HS + 时间 + 混淆串，18 位）
//   - cards / redeem_codes / guest_purchases 里的引用同步改掉（ledger 是只增
//     不改的账本，保留历史快照，见下面 refs 的说明）
//
// 判定条件：upstream_order_no 为空（从未归档）或与 order_number 相同
// （归档了但没换单号），两种都是「上游号仍当本地单号用」的状态。
// 不能用单一条件：早一版迁移只回填了 upstream_order_no 而没换单号。
//
// 另外还要做一次「重映射」：上一版迁移用的是 HS + sha256(旧单号) 前 10 位 hex，
// 旧单号可推导，等于谁都能算出别人的新单号。这类行（长度 12、HS+10 位 hex、
// 且已有 upstream_order_no）改用 upstream_order_no + created_at 重新生成。
// 新格式固定 18 位，所以重跑不会重复处理，整个迁移保持启动幂等。
func migrateLegacyOrderNumbers(db *sql.DB) error {
	type legacyOrder struct {
		no        string
		upstream  string
		createdAt int64
	}

	// 先预热混淆密钥（必要时生成并落库），保证下面所有单号都用同一把密钥推导。
	legacyOrderSecret(db)

	rows, e := db.Query(`SELECT order_number, COALESCE(upstream_order_no,''), created_at FROM orders
		WHERE COALESCE(upstream_order_no,'') = '' OR order_number = upstream_order_no`)
	if e != nil {
		return e
	}
	var legacy []legacyOrder
	for rows.Next() {
		var it legacyOrder
		if rows.Scan(&it.no, &it.upstream, &it.createdAt) == nil && it.no != "" {
			// Empty supplier IDs are valid for self-fulfilled and rejected purchases.
			// Never rename an existing local order or turn its pickup code into a supplier ID.
			if redeemOrderNoFormat(it.no) || (strings.HasPrefix(it.no, "HS") && !isLegacyOrderNoFormat(it.no)) {
				continue
			}
			legacy = append(legacy, it)
		}
	}
	rows.Close()

	// 重映射候选：上一版 12 位格式且已归档上游单号的行。
	// 排除 order_number = upstream_order_no 的情况，那属于上面 legacy 的判定范围。
	rows, e = db.Query(`SELECT order_number, upstream_order_no, created_at FROM orders
		WHERE COALESCE(upstream_order_no,'') <> '' AND order_number <> upstream_order_no
		  AND LENGTH(order_number) = 12`)
	if e != nil {
		return e
	}
	var remap []legacyOrder
	for rows.Next() {
		var it legacyOrder
		if rows.Scan(&it.no, &it.upstream, &it.createdAt) == nil && isLegacyOrderNoFormat(it.no) {
			remap = append(remap, it)
		}
	}
	rows.Close()

	if len(legacy) == 0 && len(remap) == 0 {
		return nil
	}

	// 引用表：列名 → 表名。只改指向 orders.order_number 的那些。
	//
	// ledger 不在此列：账本按设计只增不改（migrate 里 ledger_no_update /
	// ledger_no_delete 两个触发器会直接 ABORT），其中的 order_number 只是
	// 记账时的历史快照，且没有任何查询按它反查订单，改了反而破坏不可篡改语义。
	refs := []struct{ table, column string }{
		{"cards", "order_number"},
		{"redeem_codes", "order_number"},
	}

	tx, e := db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()

	// renameOrder 改单号并同步所有引用表；撞号返回 false 由调用方跳过。
	renameOrder := func(old, newNo, upstream string) (bool, error) {
		if old == newNo {
			return false, nil
		}
		// 极少数情况下新单号可能与已有单碰撞（同一旧号撞上同秒），跳过避免写坏数据
		var exists int
		if e := tx.QueryRow("SELECT COUNT(*) FROM orders WHERE order_number = ?", newNo).Scan(&exists); e != nil {
			return false, e
		}
		if exists > 0 {
			return false, nil
		}
		if _, e := tx.Exec(`UPDATE orders SET order_number = ?, upstream_order_no = ? WHERE order_number = ?`,
			newNo, upstream, old); e != nil {
			return false, e
		}
		for _, r := range refs {
			if _, e := tx.Exec(fmt.Sprintf("UPDATE %s SET %s = ? WHERE %s = ?", r.table, r.column, r.column),
				newNo, old); e != nil {
				return false, e
			}
		}
		// guest_purchases.upstream_order_no 历史语义存的是本地订单号
		if _, e := tx.Exec(`UPDATE guest_purchases SET upstream_order_no = ? WHERE upstream_order_no = ?`,
			newNo, old); e != nil {
			return false, e
		}
		return true, nil
	}

	for _, it := range legacy {
		if _, e := renameOrder(it.no, newLegacyOrderNo(it.no, it.createdAt), it.no); e != nil {
			return e
		}
	}
	// 重映射：用已归档的上游单号重新生成，upstream_order_no 保持不变。
	for _, it := range remap {
		if _, e := renameOrder(it.no, newLegacyOrderNo(it.upstream, it.createdAt), it.upstream); e != nil {
			return e
		}
	}
	return tx.Commit()
}

// backfillRedeemOrderSaleMoney 给历史兑换码订单补记销售额。
//
// 旧逻辑里 payment='code' 的订单会把 sale_money 强制清零，后台「销售额 / 毛利」
// 因此长期偏低（成本照记，收入为 0，毛利甚至是负的）。兑换码在别的平台也是
// 按售价卖出去的，只是收款不发生在站内，所以按「数量 × 售价」补记一次。
//
// 幂等：只处理 money 与 sale_money 都为 0、确实被兑换码核销过（redeem_codes
// 里有对应 order_number）、且能查到售价的订单。已经补过的行不会再次命中。
func backfillRedeemOrderSaleMoney(db *sql.DB) error {
	_, e := db.Exec(`UPDATE orders SET
			money = ROUND(count * COALESCE((SELECT COALESCE(NULLIF(final_price, 0), sales_price, 0)
				FROM products WHERE goods_id = orders.goods_id), 0), 4),
			sale_money = ROUND(count * COALESCE((SELECT COALESCE(NULLIF(final_price, 0), sales_price, 0)
				FROM products WHERE goods_id = orders.goods_id), 0), 4)
		WHERE COALESCE(money, 0) = 0 AND COALESCE(sale_money, 0) = 0 AND count > 0
			AND EXISTS (SELECT 1 FROM redeem_codes c WHERE c.order_number = orders.order_number)
			AND COALESCE((SELECT COALESCE(NULLIF(final_price, 0), sales_price, 0)
				FROM products WHERE goods_id = orders.goods_id), 0) > 0`)
	return e
}

// redeemOrderNoFormat 判断字符串是不是兑换码格式（14 位旧码或 19 位新码），
// 用来确认「可以拿它当业务订单号」。与 store.NormalizeCode 的输出格式一致，
// 这里不能 import store（会循环依赖），所以就地实现一份。
func redeemOrderNoFormat(no string) bool {
	n := strings.ToUpper(strings.TrimSpace(no))
	// 14 = 旧版 12 位码 + 2 个分隔符；19 = 新版 16 位码 + 3 个分隔符
	if len(n) != 14 && len(n) != 19 {
		return false
	}
	for i, r := range n {
		if (i+1)%5 == 0 {
			if r != '-' {
				return false
			}
			continue
		}
		if !(r >= '0' && r <= '9' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	return true
}

// normalizeRedeemCode 把兑换码规整成标准格式（去掉分隔符后按 4 位重排）。
func normalizeRedeemCode(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToUpper(strings.TrimSpace(raw)) {
		if r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' {
			b.WriteRune(r)
		}
	}
	digits := b.String()
	width := 0
	switch len(digits) {
	case 16:
		width = 16
	case 12:
		// 旧一代兑换码，保持 12 位
		width = 12
	default:
		return strings.ToUpper(strings.TrimSpace(raw))
	}
	out := make([]byte, 0, width+width/4)
	for i := 0; i < width; i++ {
		if i > 0 && i%4 == 0 {
			out = append(out, '-')
		}
		out = append(out, digits[i])
	}
	return string(out)
}

// migrateRedeemOrderNumbers 把历史兑换码订单的业务单号改成兑换码本身。
//
// 兑换码是用户手里的凭证，查询/取件都是输兑换码。以前下单还会另生成一个
// HS 开头的内部单号，用户要对着两个号发愁（而且自营单根本不调上游，
// upstream_order_no 里那串 HS… 也不是真的上游单号）。
//
// 只改「能确认是兑换码核销单」的行：redeem_codes.order_number 指向它，
// 且该兑换码格式合法。ledger 是只增不改的账本（有 ABORT 触发器），
// 兑换单本来就不写账本，这里也仍然不碰。
//
// 幂等：改完 order_number 就等于 code，下次不会再次命中。
func migrateRedeemOrderNumbers(db *sql.DB) error {
	type row struct{ order, code string }
	rows, e := db.Query(`SELECT c.order_number, c.code FROM redeem_codes c
		JOIN orders o ON o.order_number = c.order_number
		WHERE COALESCE(c.order_number,'') <> '' AND c.order_number <> c.code`)
	if e != nil {
		return e
	}
	var todo []row
	for rows.Next() {
		var it row
		if rows.Scan(&it.order, &it.code) == nil && redeemOrderNoFormat(it.code) {
			todo = append(todo, it)
		}
	}
	rows.Close()
	if len(todo) == 0 {
		return nil
	}

	tx, e := db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	for _, it := range todo {
		newNo := normalizeRedeemCode(it.code)
		if !redeemOrderNoFormat(newNo) {
			continue
		}
		var exists int
		if e := tx.QueryRow("SELECT COUNT(*) FROM orders WHERE order_number = ?", newNo).Scan(&exists); e != nil {
			return e
		}
		if exists > 0 {
			// 极罕見：已有同名单，跳过避免写坏引用
			log.Printf("[hstore] 兑换码订单改号跳过 %s -> %s（目标单号已存在）", it.order, newNo)
			continue
		}
		if _, e := tx.Exec("UPDATE orders SET order_number = ? WHERE order_number = ?", newNo, it.order); e != nil {
			return e
		}
		for _, r := range []struct{ table, column string }{
			{"cards", "order_number"},
			{"redeem_codes", "order_number"},
		} {
			if _, e := tx.Exec(fmt.Sprintf("UPDATE %s SET %s = ? WHERE %s = ?", r.table, r.column, r.column),
				newNo, it.order); e != nil {
				return e
			}
		}
	}
	return tx.Commit()
}

func migrate(db *sql.DB) error {
	if e := addColumns(db, "order_notifications", [][2]string{{"sent_recipients", "TEXT NOT NULL DEFAULT '[]'"}}); e != nil {
		return e
	}
	if e := addColumns(db, "products", [][2]string{{"cost_price", "REAL NOT NULL DEFAULT 0"},
		{"final_price", "REAL NOT NULL DEFAULT 0"},
		{"enabled", "INTEGER NOT NULL DEFAULT 1"},
		{"manual_price", "REAL"},
		{"price_locked", "INTEGER NOT NULL DEFAULT 0"},
		{"stock_count", "INTEGER NOT NULL DEFAULT -1"},
		{"custom_name", "TEXT"},
		{"custom_desc", "TEXT"},
		{"custom_img", "TEXT"},
		{"root_category_id", "INTEGER"},
		{"stock_synced_at", "INTEGER NOT NULL DEFAULT 0"},
		// 上游商品详情原始 JSON 缓存：同步商品时写入，商详接口直接读本地，
		// 不再每次点击都回源（上游有 WAF 挑战，单次 0.7s+）。
		{"detail_json", "TEXT NOT NULL DEFAULT ''"},
		{"detail_synced_at", "INTEGER NOT NULL DEFAULT 0"},
	}); e != nil {
		return e
	}
	if _, e := db.Exec("UPDATE products SET cost_price = sales_price WHERE cost_price = 0 AND sales_price > 0"); e != nil {
		return e
	}
	if _, e := db.Exec("UPDATE products SET final_price = sales_price WHERE final_price = 0 AND sales_price > 0"); e != nil {
		return e
	}

	if e := addColumns(db, "orders", [][2]string{
		{"user_uid", "INTEGER"},
		{"sale_money", "REAL NOT NULL DEFAULT 0"},
		{"cost_money", "REAL NOT NULL DEFAULT 0"},
		{"source", "TEXT NOT NULL DEFAULT 'admin'"},
		{"settled", "INTEGER NOT NULL DEFAULT 0"},
		// 联系方式：游客下单必填，用于「订单查询」按联系方式检索
		{"contact", "TEXT NOT NULL DEFAULT ''"},
		// 上游（天启）订单号：仅管理员可见，不对外暴露
		{"upstream_order_no", "TEXT NOT NULL DEFAULT ''"},
	}); e != nil {
		return e
	}
	if _, e := db.Exec("CREATE INDEX IF NOT EXISTS idx_orders_user ON orders(user_uid)"); e != nil {
		return e
	}
	if _, e := db.Exec("CREATE INDEX IF NOT EXISTS idx_orders_contact ON orders(contact)"); e != nil {
		return e
	}
	// 历史兑换码订单没有记账销售额（旧逻辑把 payment='code' 的金额强制清零），
	// 导致后台「销售额 / 毛利」长期偏低。兑换码在别的平台同样是按售价卖出去的，
	// 只是收款不发生在站内，所以这里按「数量 × 售价」补记一次。
	if e := backfillRedeemOrderSaleMoney(db); e != nil {
		return e
	}

	if _, e := db.Exec("UPDATE pricing_rules SET rounding = 'round4' WHERE rounding = 'round2'"); e != nil {
		return e
	}

	if e := addColumns(db, "bybit_pool", [][2]string{
		{"address_trx", "TEXT NOT NULL DEFAULT ''"},
		{"address_bsc", "TEXT NOT NULL DEFAULT ''"},
		// 所有 EVM 链（BSC / Arbitrum / Polygon）共用的充值地址
		{"address_evm", "TEXT NOT NULL DEFAULT ''"},
	}); e != nil {
		return e
	}
	// 历史数据：把已有的 BSC 地址当作通用 EVM 地址（Bybit 各 EVM 链同地址）
	if _, e := db.Exec(`UPDATE bybit_pool SET address_evm = address_bsc
		WHERE COALESCE(address_evm,'') = '' AND COALESCE(address_bsc,'') <> ''`); e != nil {
		return e
	}
	// 不再冻结子账户：历史上因下单被置为 reserved 的，如果关联订单已经
	// 不在 waiting（已支付/已取消/已过期），立即释放，避免永久占住地址。
	if _, e := db.Exec(`UPDATE bybit_pool SET status='available', current_order_id=NULL, reserved_until=NULL
		WHERE status='reserved' AND NOT EXISTS (
			SELECT 1 FROM crypto_orders o WHERE o.id = bybit_pool.current_order_id AND o.status='waiting'
		)`); e != nil {
		return e
	}
	if e := addColumns(db, "crypto_orders", [][2]string{
		{"requested_cny", "REAL NOT NULL DEFAULT 0"},
		// 系统生成的支付单号：与支付宝同一套规则，用户只认这个号
		{"order_no", "TEXT NOT NULL DEFAULT ''"},
	}); e != nil {
		return e
	}
	// 历史 USDT 单没有 order_no，回填成与其它渠道一致的格式（US + 时间 + 随机）。
	// 用 rowid 做种子，保证回填唯一且幂等（已填过的不再动）。
	backfill := `UPDATE crypto_orders
		SET order_no = 'US' || strftime('%Y%m%d%H%M%S', created_at/1000, 'unixepoch', 'localtime')
		    || printf('%010X', id * 2654435761 % 1099511627776)
		WHERE COALESCE(order_no,'') = ''`
	if IsPostgres() {
		// PG 没有 strftime / printf：用 to_char + to_hex 等价实现。
		// 时区固定 Asia/Shanghai，与 SQLite 的 'localtime' 保持一致。
		backfill = `UPDATE crypto_orders
			SET order_no = 'US'
			    || to_char(to_timestamp(created_at/1000) AT TIME ZONE 'Asia/Shanghai', 'YYYYMMDDHH24MISS')
			    || upper(lpad(to_hex((id * 2654435761) % 1099511627776), 10, '0'))
			WHERE COALESCE(order_no,'') = ''`
	}
	if _, e := db.Exec(backfill); e != nil {
		return e
	}
	if _, e := db.Exec("CREATE INDEX IF NOT EXISTS idx_crypto_orders_no ON crypto_orders(order_no)"); e != nil {
		return e
	}
	// 同一地址上只能有一笔「等待付款 / 已过期且未到账」的订单占用同一个 USDT 金额，
	// 否则用户转账后无法判断钱属于哪一单（串单）。
	// 唯一性只需在「地址（pool_id）内」成立：不同地址各自收相同金额互不干扰，
	// 到账匹配靠「地址 + 金额 + 链」三者。
	// 选金额是「先查再插」，并发下可能挑到同一个尾数，这里用部分唯一索引在 DB 层兜底，
	// 插入失败由调用方重试。万一历史数据已有冲突，跳过索引而不让启动失败。
	if _, e := db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_crypto_orders_amount_open
		ON crypto_orders(pool_id, usdt_amount)
		WHERE status IN ('waiting','expired') AND COALESCE(txid,'') = ''`); e != nil {
		log.Printf("[hstore] 跳过 USDT 金额唯一索引（历史数据存在重复）: %v", e)
	}
	// 历史订单：旧版本直接把天启返回的 orderNumber 当本地单号写入，
	// 导致用户看到的「订单号」就是上游单号。这里把它们彻底解耦：
	//   1) 旧单号存进 upstream_order_no（管理员仍可排查）
	//   2) 重新生成本地单号 HS+时间+带密钥混淆串，并同步更新引用表
	// 用 upstream_order_no 为空作为「未迁移」标记，保证幂等。
	if e := migrateLegacyOrderNumbers(db); e != nil {
		return e
	}
	// 兑换码核销单直接用兑换码当业务订单号（用户只认兑换码），
	// 这里把历史兑换单的内部单号改成兑换码，并同步更新 cards / redeem_codes 引用。
	if e := migrateRedeemOrderNumbers(db); e != nil {
		log.Printf("[hstore] 兑换码订单改号失败: %v", e)
		return e
	}
	if _, e := db.Exec("CREATE INDEX IF NOT EXISTS idx_orders_upstream ON orders(upstream_order_no)"); e != nil {
		return e
	}
	if e := addColumns(db, "alipay_orders", [][2]string{
		{"ended_at", "INTEGER NOT NULL DEFAULT 0"},
		{"collection_code", "TEXT NOT NULL DEFAULT ''"},
	}); e != nil {
		return e
	}
	if _, e := db.Exec("UPDATE alipay_orders SET ended_at = expires_at WHERE ended_at = 0"); e != nil {
		return e
	}

	// 游客直购的联系方式：下单必填，用于「订单查询」按联系方式检索
	if e := addColumns(db, "guest_purchases", [][2]string{
		{"contact", "TEXT NOT NULL DEFAULT ''"},
	}); e != nil {
		return e
	}
	if _, e := db.Exec("CREATE INDEX IF NOT EXISTS idx_guest_purchases_contact ON guest_purchases(contact)"); e != nil {
		return e
	}

	if e := addColumns(db, "products", [][2]string{
		{"fulfillment", "TEXT NOT NULL DEFAULT 'upstream'"},
		{"fallback_goods_id", "INTEGER NOT NULL DEFAULT 0"},
	}); e != nil {
		return e
	}
	// 启动时幂等校准自营商品冗余库存字段，确保旧库升级后前台按库存排序立即准确。
	if _, e := db.Exec(`UPDATE products
		SET stock_count = (SELECT COUNT(*) FROM self_stock s WHERE s.goods_id = products.goods_id AND s.status = 'available')
		WHERE fulfillment = 'self'`); e != nil {
		return e
	}
	if e := addColumns(db, "redeem_codes", [][2]string{
		{"start_at", "INTEGER"},
		{"end_at", "INTEGER"},
		{"goods_id", "INTEGER"},
		{"goods_count", "INTEGER NOT NULL DEFAULT 1"},
		{"order_number", "TEXT NOT NULL DEFAULT ''"},
		{"redeeming_at", "INTEGER"},
	}); e != nil {
		return e
	}
	if _, e := db.Exec("CREATE INDEX IF NOT EXISTS idx_redeem_codes_order ON redeem_codes(order_number)"); e != nil {
		return e
	}

	if IsPostgres() {
		// PG 的触发器语法与 SQLite 不同：要先建一个函数，再绑到表上。
		// 语义保持一致——账本只增不改，UPDATE/DELETE 直接报错。
		_, e := db.Exec(`
CREATE OR REPLACE FUNCTION ledger_immutable() RETURNS trigger AS $$
BEGIN
  RAISE EXCEPTION 'ledger is immutable';
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS ledger_no_update ON ledger;
CREATE TRIGGER ledger_no_update BEFORE UPDATE ON ledger
  FOR EACH ROW EXECUTE FUNCTION ledger_immutable();
DROP TRIGGER IF EXISTS ledger_no_delete ON ledger;
CREATE TRIGGER ledger_no_delete BEFORE DELETE ON ledger
  FOR EACH ROW EXECUTE FUNCTION ledger_immutable();
`)
		return e
	}
	_, e := db.Exec(`
CREATE TRIGGER IF NOT EXISTS ledger_no_update
  BEFORE UPDATE ON ledger BEGIN SELECT RAISE(ABORT, 'ledger is immutable'); END;
CREATE TRIGGER IF NOT EXISTS ledger_no_delete
  BEFORE DELETE ON ledger BEGIN SELECT RAISE(ABORT, 'ledger is immutable'); END;
`)
	return e
}

// HashPassword 生成 "hexSalt:hexHash"。
// 与 Node 版 crypto.scryptSync(password, saltString, 32) 完全一致：
// Node 把 salt 当作字符串传入，用的是它的 UTF-8 字节，而非 hex 解码后的字节。
func HashPassword(password string) string {
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	salt := hex.EncodeToString(raw)
	key, e := scrypt.Key([]byte(password), []byte(salt), 16384, 8, 1, 32)
	if e != nil {
		return ""
	}
	return salt + ":" + hex.EncodeToString(key)
}

// VerifyPassword 校验 scrypt 密码（兼容 Node 版写入的历史哈希）。
func VerifyPassword(password, stored string) bool {
	parts := strings.SplitN(stored, ":", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return false
	}
	salt := parts[0]
	want, e := hex.DecodeString(parts[1])
	if e != nil || len(want) == 0 {
		return false
	}
	got, e := scrypt.Key([]byte(password), []byte(salt), 16384, 8, 1, len(want))
	if e != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

func seed(db *sql.DB) error {
	now := time.Now().UnixMilli()

	var n int
	_ = db.QueryRow("SELECT COUNT(*) FROM pricing_rules").Scan(&n)
	if n == 0 {
		if _, e := db.Exec(`INSERT INTO pricing_rules(name, scope, scope_id, formula_type, amount, percent, multiplier, fixed, rounding, priority, enabled, created_at, updated_at)
			VALUES('全站默认加价 10%', 'global', '', 'ratio', 0, 10, 1, 0, 'round4', 0, 1, ?, ?)`, now, now); e != nil {
			return e
		}
	}

	_ = db.QueryRow("SELECT COUNT(*) FROM levels").Scan(&n)
	if n == 0 {
		rows := [][3]any{
			{"普通会员", 0, 1.0},
			{"白银会员", 500, 0.98},
			{"黄金会员", 2000, 0.95},
			{"钻石会员", 5000, 0.92},
		}
		for i, r := range rows {
			if _, e := db.Exec("INSERT INTO levels(name, threshold, discount, sort, created_at, updated_at) VALUES(?,?,?,?,?,?)",
				r[0], r[1], r[2], i, now, now); e != nil {
				return e
			}
		}
	}

	_ = db.QueryRow("SELECT COUNT(*) FROM users").Scan(&n)
	if n == 0 {
		var basic int
		_ = db.QueryRow("SELECT id FROM levels ORDER BY threshold ASC LIMIT 1").Scan(&basic)
		// 首次启动只建管理员；普通用户由站点自行注册 / 后台创建。
		if _, e := db.Exec(`INSERT INTO users(username, nickname, password, phone, email, role, status, balance, total_spent, level_id, level_locked, created_at, updated_at)
			VALUES('admin','系统管理员',?,'','','admin','active',0,0,?,0,?,?)`, HashPassword("admin123"), basic, now, now); e != nil {
			return e
		}
	}

	// 业务配置一律在管理后台维护（写入 sync_meta），不再从环境变量读取。
	metaDefaults := [][2]string{
		{"bybit_chain", "TRX"},
		{"bybit_rate", "7.2"},
		{"bybit_min_usdt", "2"},
		{"bybit_pool_uids", "598363709,598363661"},
		{"bybit_enabled", "1"},
		{"alipay_enabled", "0"},
		{"alipay_env", "production"},
		{"alipay_min_cny", "1"},
		{"alipay_max_cny", "5000"},
		{"alipay_product_name", "账户余额充值"},
		{"alipay_order_ttl_seconds", "300"},
		{"alipay_amount_offset_max_cents", "99"},
		{"alipay_cooldown_seconds", "600"},
		{"alipay_active_scan_seconds", "8"},
		{"alipay_normal_scan_seconds", "60"},
		{"alipay_safety_lag_seconds", "10"},
		{"alipay_lookback_seconds", "3600"},
	}
	for _, kv := range metaDefaults {
		if kv[1] == "" {
			continue
		}
		if _, e := db.Exec("INSERT INTO sync_meta(key, value) VALUES(?, ?) ON CONFLICT DO NOTHING", kv[0], kv[1]); e != nil {
			return e
		}
	}

	_ = db.QueryRow("SELECT COUNT(*) FROM announcements").Scan(&n)
	if n == 0 {
		rows := [][3]any{
			{"系统公告", "系统已完成上游商品同步，价格与库存实时更新", 40},
			{"新增专区", "新增「谷歌邮箱」企业号专区，支持批量采购", 30},
			{"兑换码", "兑换码支持自定义有效期，过期自动失效", 20},
			{"订单提示", "下单后请在「个人中心 - 我的订单」查看卡券", 10},
		}
		for _, r := range rows {
			if _, e := db.Exec("INSERT INTO announcements(type, title, content, enabled, sort, created_at, updated_at) VALUES('normal', ?, ?, 1, ?, ?, ?)",
				r[0], r[1], r[2], now, now); e != nil {
				return e
			}
		}
	}

	// 地址池：把配置里的 UID 补齐
	var uids string
	_ = db.QueryRow("SELECT value FROM sync_meta WHERE key = 'bybit_pool_uids'").Scan(&uids)
	for _, uid := range strings.Split(uids, ",") {
		uid = strings.TrimSpace(uid)
		if uid == "" {
			continue
		}
		if _, e := db.Exec("INSERT INTO bybit_pool(sub_uid, chain, status, updated_at) VALUES(?, 'TRX', 'available', ?) ON CONFLICT DO NOTHING", uid, now); e != nil {
			return e
		}
	}
	return nil
}

// backfillRootCategory 给缺 root_category_id 的商品按 dir_ids 回填顶级板块。
func backfillRootCategory(db *sql.DB) {
	type cat struct {
		id     int
		parent *int
	}
	cats := map[int]cat{}
	rows, e := db.Query("SELECT id, parent_id FROM categories")
	if e != nil {
		return
	}
	for rows.Next() {
		var c cat
		if rows.Scan(&c.id, &c.parent) == nil {
			cats[c.id] = c
		}
	}
	rows.Close()
	if len(cats) == 0 {
		return
	}
	rootOf := func(id int) (int, bool) {
		cur, ok := cats[id]
		guard := 0
		for ok && cur.parent != nil && guard < 20 {
			cur, ok = cats[*cur.parent]
			guard++
		}
		if !ok {
			return 0, false
		}
		return cur.id, true
	}

	prows, e := db.Query("SELECT goods_id, dir_ids FROM products WHERE root_category_id IS NULL")
	if e != nil {
		return
	}
	type upd struct {
		goodsID int
		root    int
	}
	var list []upd
	for prows.Next() {
		var gid int
		var dirs string
		if prows.Scan(&gid, &dirs) != nil {
			continue
		}
		for _, d := range parseIntList(dirs) {
			if r, ok := rootOf(d); ok {
				list = append(list, upd{gid, r})
				break
			}
		}
	}
	prows.Close()
	for _, u := range list {
		_, _ = db.Exec("UPDATE products SET root_category_id = ? WHERE goods_id = ?", u.root, u.goodsID)
	}
}

// parseIntList 解析 JSON 数字数组（避免为小工具引入 encoding/json 依赖链）。
func parseIntList(s string) []int {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "[")
	s = strings.TrimSuffix(s, "]")
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]int, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if v, e := strconv.Atoi(p); e == nil {
			out = append(out, v)
		}
	}
	return out
}

// ===== sync_meta =====

// GetMeta 读配置项，不存在返回空串。
func GetMeta(key string) string {
	db := Must()
	var v string
	if e := db.QueryRow("SELECT value FROM sync_meta WHERE key = ?", key).Scan(&v); e != nil {
		return ""
	}
	return v
}

// SetMeta 写配置项。
func SetMeta(key, value string) error {
	_, e := Must().Exec("INSERT INTO sync_meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value", key, value)
	return e
}

var (
	secretOnce sync.Once
	secretVal  string
)

// SessionSecret 返回会话签名密钥。
// 首次启动随机生成 32 字节并写入 sync_meta，之后固定不变：
// 既不需要任何配置，也避免硬编码默认值被用来伪造会话。
func SessionSecret() string {
	secretOnce.Do(func() {
		if v := GetMeta("session_secret"); v != "" {
			secretVal = v
			return
		}
		buf := make([]byte, 32)
		if _, e := rand.Read(buf); e != nil {
			// 极端情况下退化为进程内随机值，仅影响重启后的登录态
			secretVal = strconv.FormatInt(time.Now().UnixNano(), 36)
			return
		}
		secretVal = hex.EncodeToString(buf)
		_ = SetMeta("session_secret", secretVal)
	})
	return secretVal
}

// SignSession 生成 uid.hmac 形式的会话 token。
func SignSession(uid int) string {
	mac := hmac.New(sha256.New, []byte(SessionSecret()))
	mac.Write([]byte(strconv.Itoa(uid)))
	sig := hex.EncodeToString(mac.Sum(nil))[:24]
	return strconv.Itoa(uid) + "." + sig
}

// VerifySession 校验会话 token，返回 uid。
func VerifySession(token string) (int, bool) {
	parts := strings.SplitN(token, ".", 2)
	if len(parts) != 2 {
		return 0, false
	}
	uid, e := strconv.Atoi(parts[0])
	if e != nil || uid <= 0 {
		return 0, false
	}
	want := SignSession(uid)
	wantSig := strings.SplitN(want, ".", 2)[1]
	if len(parts[1]) != len(wantSig) {
		return 0, false
	}
	if subtle.ConstantTimeCompare([]byte(parts[1]), []byte(wantSig)) != 1 {
		return 0, false
	}
	return uid, true
}
