package db

// schemaPG 是 PostgreSQL 版本的建表语句。
//
// 由 SQLite schema 机械转换而来，只改了这几处：
//   - INTEGER PRIMARY KEY AUTOINCREMENT → BIGSERIAL PRIMARY KEY
//   - REAL → DOUBLE PRECISION
//   - 其余 INTEGER → BIGINT（SQLite 的 INTEGER 是 64 位，PG 默认是 32 位）
//
// 其它（部分唯一索引、ON CONFLICT 等）两边语法一致，原样保留。
const schemaPG = `
CREATE TABLE IF NOT EXISTS categories (
  id         BIGINT PRIMARY KEY,
  name       TEXT    NOT NULL,
  img        TEXT    NOT NULL DEFAULT '',
  parent_id  BIGINT,
  platform   TEXT    NOT NULL DEFAULT 'other',
  updated_at BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS products (
  goods_id     BIGINT PRIMARY KEY,
  name         TEXT    NOT NULL,
  face_value   DOUBLE PRECISION    NOT NULL DEFAULT 0,
  sales_price  DOUBLE PRECISION    NOT NULL DEFAULT 0,
  goods_type   BIGINT NOT NULL DEFAULT 1,
  warranty_days BIGINT NOT NULL DEFAULT 0,
  status       BIGINT NOT NULL DEFAULT 1,
  multiple     BIGINT NOT NULL DEFAULT 1,
  is_repeat    BIGINT NOT NULL DEFAULT 0,
  is_ref_order BIGINT NOT NULL DEFAULT 0,
  is_ref_money BIGINT NOT NULL DEFAULT 0,
  sku_type     BIGINT NOT NULL DEFAULT 0,
  img_url      TEXT    NOT NULL DEFAULT '',
  dir_ids      TEXT    NOT NULL DEFAULT '[]',
  platform     TEXT    NOT NULL DEFAULT 'other',
  updated_at   BIGINT NOT NULL,
  stock_count  BIGINT NOT NULL DEFAULT -1,
  custom_name  TEXT,
  custom_desc  TEXT,
  custom_img   TEXT,
  root_category_id BIGINT,
  stock_synced_at BIGINT NOT NULL DEFAULT 0,
  detail_json  TEXT    NOT NULL DEFAULT '',
  detail_synced_at BIGINT NOT NULL DEFAULT 0,
  fulfillment TEXT NOT NULL DEFAULT 'upstream',
  fallback_goods_id BIGINT NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS orders (
  order_number TEXT PRIMARY KEY,
  outer_number TEXT NOT NULL DEFAULT '',
  goods_id     BIGINT NOT NULL,
  goods_name   TEXT NOT NULL DEFAULT '',
  count        BIGINT NOT NULL DEFAULT 0,
  money        DOUBLE PRECISION NOT NULL DEFAULT 0,
  status       BIGINT NOT NULL DEFAULT 1,
  result       TEXT NOT NULL DEFAULT '',
  ret_money    DOUBLE PRECISION NOT NULL DEFAULT 0,
  platform     TEXT NOT NULL DEFAULT 'other',
  upstream_order_no TEXT NOT NULL DEFAULT '',
  created_at   BIGINT NOT NULL,
  updated_at   BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS order_notifications (
  order_number TEXT NOT NULL,
  kind         TEXT NOT NULL,
  status       TEXT NOT NULL DEFAULT 'pending',
  attempts     BIGINT NOT NULL DEFAULT 0,
  last_error   TEXT NOT NULL DEFAULT '',
  created_at   BIGINT NOT NULL,
  updated_at   BIGINT NOT NULL,
  sent_at      BIGINT,
  sent_recipients TEXT NOT NULL DEFAULT '[]',
  PRIMARY KEY (order_number, kind)
);

CREATE TABLE IF NOT EXISTS cards (
  card_id        TEXT PRIMARY KEY,
  order_number   TEXT NOT NULL,
  card_no        TEXT NOT NULL DEFAULT '',
  card_pwd       TEXT NOT NULL DEFAULT '',
  status         BIGINT NOT NULL DEFAULT 0,
  cancel_request BIGINT NOT NULL DEFAULT 0,
  result         TEXT NOT NULL DEFAULT '',
  created_at     BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS users (
  uid          BIGSERIAL PRIMARY KEY,
  username     TEXT NOT NULL UNIQUE,
  nickname     TEXT NOT NULL DEFAULT '',
  password     TEXT NOT NULL DEFAULT '',
  phone        TEXT NOT NULL DEFAULT '',
  email        TEXT NOT NULL DEFAULT '',
  role         TEXT NOT NULL DEFAULT 'user',
  status       TEXT NOT NULL DEFAULT 'active',
  balance      DOUBLE PRECISION NOT NULL DEFAULT 0,
  total_spent  DOUBLE PRECISION NOT NULL DEFAULT 0,
  level_id     BIGINT,
  level_locked BIGINT NOT NULL DEFAULT 0,
  created_at   BIGINT NOT NULL,
  updated_at   BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS ledger (
  id             BIGSERIAL PRIMARY KEY,
  uid            BIGINT NOT NULL,
  type           TEXT NOT NULL,
  amount         DOUBLE PRECISION NOT NULL,
  balance_before DOUBLE PRECISION NOT NULL,
  balance_after  DOUBLE PRECISION NOT NULL,
  order_number   TEXT NOT NULL DEFAULT '',
  code           TEXT NOT NULL DEFAULT '',
  operator_id    BIGINT,
  remark         TEXT NOT NULL DEFAULT '',
  created_at     BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS audit_logs (
  id          BIGSERIAL PRIMARY KEY,
  operator_id BIGINT,
  action      TEXT NOT NULL,
  target_type TEXT NOT NULL DEFAULT '',
  target_id   TEXT NOT NULL DEFAULT '',
  before_json TEXT NOT NULL DEFAULT '',
  after_json  TEXT NOT NULL DEFAULT '',
  remark      TEXT NOT NULL DEFAULT '',
  created_at  BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS pricing_rules (
  id           BIGSERIAL PRIMARY KEY,
  name         TEXT NOT NULL,
  scope        TEXT NOT NULL DEFAULT 'global',
  scope_id     TEXT NOT NULL DEFAULT '',
  formula_type TEXT NOT NULL DEFAULT 'fixed_add',
  amount       DOUBLE PRECISION NOT NULL DEFAULT 0,
  percent      DOUBLE PRECISION NOT NULL DEFAULT 0,
  multiplier   DOUBLE PRECISION NOT NULL DEFAULT 1,
  fixed        DOUBLE PRECISION NOT NULL DEFAULT 0,
  rounding     TEXT NOT NULL DEFAULT 'round2',
  priority     BIGINT NOT NULL DEFAULT 0,
  enabled      BIGINT NOT NULL DEFAULT 1,
  created_at   BIGINT NOT NULL,
  updated_at   BIGINT NOT NULL
);

-- 商品阶梯折扣：满 min_count 件时按 discount 打折（在加价模板后的 final_price 基础上）。
-- 同一商品可配置多档，取满足条件的最高 min_count 那一档。
CREATE TABLE IF NOT EXISTS product_tier_discounts (
  id         BIGSERIAL PRIMARY KEY,
  goods_id   BIGINT NOT NULL,
  min_count  BIGINT NOT NULL,
  discount   DOUBLE PRECISION NOT NULL DEFAULT 1,
  created_at BIGINT NOT NULL,
  updated_at BIGINT NOT NULL,
  UNIQUE(goods_id, min_count)
);

CREATE INDEX IF NOT EXISTS idx_tier_discounts_goods ON product_tier_discounts(goods_id, min_count);

CREATE TABLE IF NOT EXISTS levels (
  id         BIGSERIAL PRIMARY KEY,
  name       TEXT NOT NULL,
  threshold  DOUBLE PRECISION NOT NULL DEFAULT 0,
  discount   DOUBLE PRECISION NOT NULL DEFAULT 1,
  sort       BIGINT NOT NULL DEFAULT 0,
  created_at BIGINT NOT NULL,
  updated_at BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS redeem_batches (
  id             BIGSERIAL PRIMARY KEY,
  name           TEXT NOT NULL,
  face_value     DOUBLE PRECISION NOT NULL DEFAULT 0,
  count          BIGINT NOT NULL DEFAULT 0,
  used_count     BIGINT NOT NULL DEFAULT 0,
  start_at       BIGINT,
  end_at         BIGINT,
  per_user_limit BIGINT NOT NULL DEFAULT 0,
  status         TEXT NOT NULL DEFAULT 'active',
  created_at     BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS redeem_codes (
  id           BIGSERIAL PRIMARY KEY,
  batch_id     BIGINT NOT NULL DEFAULT 0,
  code         TEXT NOT NULL UNIQUE,
  face_value   DOUBLE PRECISION NOT NULL DEFAULT 0,
  goods_id     BIGINT,
  goods_count  BIGINT NOT NULL DEFAULT 1,
  order_number TEXT NOT NULL DEFAULT '',
  status       TEXT NOT NULL DEFAULT 'unused',
  used_by      BIGINT,
  used_at      BIGINT,
  redeeming_at BIGINT,
  start_at     BIGINT,
  end_at       BIGINT,
  created_at   BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS redeem_failures (
  id         BIGSERIAL PRIMARY KEY,
  uid        BIGINT NOT NULL,
  created_at BIGINT NOT NULL
);

-- 自营库存：一行一条卡密（如邮箱账号整行），发货时不调上游
CREATE TABLE IF NOT EXISTS self_stock (
  id           BIGSERIAL PRIMARY KEY,
  goods_id     BIGINT NOT NULL,
  content      TEXT    NOT NULL,
  status       TEXT    NOT NULL DEFAULT 'available',
  order_number TEXT    NOT NULL DEFAULT '',
  source       TEXT    NOT NULL DEFAULT '',
  source_id    TEXT    NOT NULL DEFAULT '',
  created_at   BIGINT NOT NULL,
  sold_at      BIGINT NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_self_stock_goods ON self_stock(goods_id, status);
CREATE UNIQUE INDEX IF NOT EXISTS idx_self_stock_source ON self_stock(source, source_id) WHERE source_id <> '';

CREATE TABLE IF NOT EXISTS bybit_pool (
  id               BIGSERIAL PRIMARY KEY,
  sub_uid          TEXT NOT NULL UNIQUE,
  username         TEXT NOT NULL DEFAULT '',
  address          TEXT NOT NULL DEFAULT '',
  address_trx      TEXT NOT NULL DEFAULT '',
  address_bsc      TEXT NOT NULL DEFAULT '',
  chain            TEXT NOT NULL DEFAULT 'TRX',
  status           TEXT NOT NULL DEFAULT 'available',
  current_order_id BIGINT,
  reserved_until   BIGINT,
  updated_at       BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS crypto_orders (
  id             BIGSERIAL PRIMARY KEY,
  uid            BIGINT NOT NULL,
  order_no       TEXT NOT NULL DEFAULT '',
  pool_id        BIGINT NOT NULL,
  sub_uid        TEXT NOT NULL,
  address        TEXT NOT NULL,
  chain          TEXT NOT NULL,
  requested_cny  DOUBLE PRECISION NOT NULL DEFAULT 0,
  requested_usdt TEXT NOT NULL,
  usdt_amount    TEXT NOT NULL,
  rate           DOUBLE PRECISION NOT NULL,
  credit_cny     DOUBLE PRECISION NOT NULL DEFAULT 0,
  status         TEXT NOT NULL DEFAULT 'waiting',
  txid           TEXT UNIQUE,
  received_usdt  TEXT,
  credited       DOUBLE PRECISION,
  expires_at     BIGINT NOT NULL,
  created_at     BIGINT NOT NULL,
  paid_at        BIGINT
);

CREATE INDEX IF NOT EXISTS idx_crypto_orders_status ON crypto_orders(status);
CREATE INDEX IF NOT EXISTS idx_crypto_orders_uid ON crypto_orders(uid);
-- order_no 的索引在 migrate() 里建：老库这张表没有该列，
-- 这里建会因列不存在而启动失败。

CREATE TABLE IF NOT EXISTS alipay_orders (
  id                 BIGSERIAL PRIMARY KEY,
  uid                BIGINT NOT NULL,
  order_no           TEXT NOT NULL UNIQUE,
  checkout_hash      TEXT NOT NULL UNIQUE,
  collection_code    TEXT NOT NULL DEFAULT '',
  requested_cents    BIGINT NOT NULL,
  payable_cents      BIGINT NOT NULL,
  payment_status     TEXT NOT NULL DEFAULT 'UNPAID',
  checkout_status    TEXT NOT NULL DEFAULT 'OPEN',
  payment_basis      TEXT NOT NULL DEFAULT 'NONE',
  received_cents     BIGINT,
  alipay_order_no    TEXT NOT NULL DEFAULT '',
  ledger_entry_id    BIGINT,
  credited           DOUBLE PRECISION,
  expires_at         BIGINT NOT NULL,
  ended_at           BIGINT NOT NULL DEFAULT 0,
  cooldown_until     BIGINT NOT NULL DEFAULT 0,
  created_at         BIGINT NOT NULL,
  updated_at         BIGINT NOT NULL,
  paid_at            BIGINT,
  last_error         TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_alipay_orders_uid ON alipay_orders(uid, created_at);
CREATE INDEX IF NOT EXISTS idx_alipay_orders_payable ON alipay_orders(payable_cents);
CREATE INDEX IF NOT EXISTS idx_alipay_orders_status ON alipay_orders(payment_status, checkout_status);

CREATE TABLE IF NOT EXISTS alipay_amount_slots (
  payable_cents  BIGINT PRIMARY KEY,
  order_id       BIGINT NOT NULL,
  occupied_from  BIGINT NOT NULL,
  released_at    BIGINT,
  cooldown_until BIGINT NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_alipay_slots_order ON alipay_amount_slots(order_id);

CREATE TABLE IF NOT EXISTS alipay_ledger_entries (
  id                    BIGSERIAL PRIMARY KEY,
  external_event_id     TEXT NOT NULL UNIQUE,
  account_log_id        TEXT NOT NULL DEFAULT '',
  occurred_at           BIGINT NOT NULL,
  occurred_precision_ms BIGINT NOT NULL DEFAULT 1000,
  amount_cents          BIGINT NOT NULL,
  direction             TEXT NOT NULL,
  alipay_order_no       TEXT NOT NULL DEFAULT '',
  merchant_order_no     TEXT NOT NULL DEFAULT '',
  trans_memo            TEXT NOT NULL DEFAULT '',
  other_account         TEXT NOT NULL DEFAULT '',
  state                 TEXT NOT NULL DEFAULT 'UNALLOCATED',
  order_id              BIGINT,
  raw_json              TEXT NOT NULL DEFAULT '',
  created_at            BIGINT NOT NULL,
  updated_at            BIGINT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_alipay_ledger_state ON alipay_ledger_entries(state, direction);
CREATE INDEX IF NOT EXISTS idx_alipay_ledger_amount ON alipay_ledger_entries(amount_cents, occurred_at);
CREATE INDEX IF NOT EXISTS idx_alipay_ledger_order ON alipay_ledger_entries(order_id);

CREATE TABLE IF NOT EXISTS alipay_scan_state (
  id              BIGINT PRIMARY KEY CHECK (id = 1),
  cursor_at       BIGINT NOT NULL DEFAULT 0,
  last_attempt_at BIGINT NOT NULL DEFAULT 0,
  last_success_at BIGINT NOT NULL DEFAULT 0,
  last_error      TEXT NOT NULL DEFAULT '',
  last_trace_id   TEXT NOT NULL DEFAULT ''
);

INSERT INTO alipay_scan_state(id) VALUES(1) ON CONFLICT DO NOTHING;


CREATE TABLE IF NOT EXISTS guest_purchases (
  id               BIGSERIAL PRIMARY KEY,
  token            TEXT NOT NULL UNIQUE,
  uid              BIGINT NOT NULL,
  guest_user       BIGINT NOT NULL DEFAULT 1,
  channel          TEXT NOT NULL,
  payment_order_id BIGINT NOT NULL,
  goods_id         BIGINT NOT NULL,
  goods_name       TEXT NOT NULL DEFAULT '',
  goods_count      BIGINT NOT NULL DEFAULT 1,
  attach_json      TEXT NOT NULL DEFAULT '[]',
  amount_cny       DOUBLE PRECISION NOT NULL DEFAULT 0,
  status           TEXT NOT NULL DEFAULT 'waiting',
  upstream_order_no TEXT NOT NULL DEFAULT '',
  outer_number     TEXT NOT NULL UNIQUE,
  last_error       TEXT NOT NULL DEFAULT '',
  created_at       BIGINT NOT NULL,
  updated_at       BIGINT NOT NULL,
  paid_at          BIGINT,
  fulfilled_at     BIGINT
);

CREATE INDEX IF NOT EXISTS idx_guest_purchases_status ON guest_purchases(status, created_at);
CREATE INDEX IF NOT EXISTS idx_guest_purchases_payment ON guest_purchases(channel, payment_order_id);

CREATE TABLE IF NOT EXISTS announcements (
  id         BIGSERIAL PRIMARY KEY,
  type       TEXT NOT NULL DEFAULT 'normal',
  title      TEXT NOT NULL DEFAULT '',
  content    TEXT NOT NULL DEFAULT '',
  enabled    BIGINT NOT NULL DEFAULT 1,
  sort       BIGINT NOT NULL DEFAULT 0,
  created_at BIGINT NOT NULL,
  updated_at BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS sync_meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS email_codes (
  id         BIGSERIAL PRIMARY KEY,
  email      TEXT NOT NULL,
  code       TEXT NOT NULL,
  ip         TEXT NOT NULL DEFAULT '',
  attempts   BIGINT NOT NULL DEFAULT 0,
  consumed   BIGINT NOT NULL DEFAULT 0,
  expires_at BIGINT NOT NULL,
  created_at BIGINT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_email_codes_email ON email_codes(email, created_at);

CREATE TABLE IF NOT EXISTS image_cache (
  key          TEXT PRIMARY KEY,
  url          TEXT NOT NULL,
  file         TEXT NOT NULL DEFAULT '',
  content_type TEXT NOT NULL DEFAULT '',
  created_at   BIGINT NOT NULL,
  updated_at   BIGINT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_products_platform ON products(platform);
CREATE INDEX IF NOT EXISTS idx_cards_order ON cards(order_number);
CREATE INDEX IF NOT EXISTS idx_orders_created ON orders(created_at);
CREATE INDEX IF NOT EXISTS idx_ledger_uid ON ledger(uid, created_at);
CREATE INDEX IF NOT EXISTS idx_redeem_codes_batch ON redeem_codes(batch_id);
CREATE INDEX IF NOT EXISTS idx_redeem_failures ON redeem_failures(uid, created_at);
`

// pgInitSQL 是 PostgreSQL 专用的初始化补丁。
//
// ROUND(double precision, integer) 在 PG 里不存在（只有 round(numeric,int)），
// 而业务 SQL 大量写成 ROUND(x, 4) 且 x 是浮点。这里补一个重载，
// 让 SQLite 风格的 ROUND 调用在 PG 上照常工作，业务 SQL 一行不用改。
const pgInitSQL = `
CREATE OR REPLACE FUNCTION round(double precision, integer) RETURNS double precision
  AS 'SELECT round($1::numeric, $2)::double precision'
  LANGUAGE sql IMMUTABLE;
`
