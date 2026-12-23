package store

import (
	"bufio"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"hstore/backend/internal/db"
	"hstore/backend/internal/model"
)

// ===== 自营库存 =====

// SelfStockCount 返回商品当前可用（未售出）的本地卡密条数。
func SelfStockCount(goodsID int) int {
	var n int
	_ = db.Must().QueryRow(
		"SELECT COUNT(*) FROM self_stock WHERE goods_id=? AND status='available'", goodsID,
	).Scan(&n)
	return n
}

// syncSelfProductStockCount 将自营商品表上的冗余 stock_count 与真实可用卡密数对齐，
// 保证商城 SQL 按 stock_count 排序时自营商品不会因旧库存值排错位。
func syncSelfProductStockCount(goodsID int) {
	if goodsID <= 0 {
		return
	}
	_, _ = db.Must().Exec(
		"UPDATE products SET stock_count=(SELECT COUNT(*) FROM self_stock WHERE goods_id=? AND status='available') WHERE goods_id=? AND fulfillment='self'",
		goodsID, goodsID,
	)
}

// SetProductSelf 切换商品的发货方式；切到自营时同步刷新库存数。
//
// 兜底已下线：不再写 fallback_goods_id，保留列中已有的历史值不动
// （历史订单追溯需要）。fallbackGoodsID 参数仅为兼容旧调用方保留。
func SetProductSelf(goodsID int, self bool, fallbackGoodsID int) bool {
	_ = fallbackGoodsID
	fulfillment := "upstream"
	if self {
		fulfillment = "self"
	}
	res, e := db.Must().Exec(
		"UPDATE products SET fulfillment=?, stock_count=? WHERE goods_id=?",
		fulfillment, SelfStockCount(goodsID), goodsID,
	)
	if e != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}

// ReserveSelfStock 原子占用 n 条库存，供下单时锁定，避免并发超卖。
func ReserveSelfStock(goodsID, n int, orderNumber string) ([]model.SelfStock, error) {
	if n <= 0 {
		return nil, nil
	}
	tx, e := db.Must().Begin()
	if e != nil {
		return nil, e
	}
	defer func() { _ = tx.Rollback() }()

	rows, e := tx.Query(
		"SELECT id, content, created_at FROM self_stock WHERE goods_id=? AND status='available' ORDER BY id LIMIT ?",
		goodsID, n,
	)
	if e != nil {
		return nil, e
	}
	var ids []int
	var items []model.SelfStock
	for rows.Next() {
		var it model.SelfStock
		if e := rows.Scan(&it.ID, &it.Content, &it.CreatedAt); e != nil {
			rows.Close()
			return nil, e
		}
		it.GoodsID = goodsID
		it.Status = "reserved"
		it.OrderNumber = orderNumber
		ids = append(ids, it.ID)
		items = append(items, it)
	}
	rows.Close()
	if len(items) < n {
		return nil, errors.New("自营库存不足")
	}
	for _, id := range ids {
		res, e := tx.Exec(
			"UPDATE self_stock SET status='reserved', order_number=? WHERE id=? AND status='available'",
			orderNumber, id,
		)
		if e != nil {
			return nil, e
		}
		if ra, _ := res.RowsAffected(); ra != 1 {
			return nil, errors.New("自营库存被其他订单占用，请重试")
		}
	}
	if e := tx.Commit(); e != nil {
		return nil, e
	}
	syncSelfProductStockCount(goodsID)
	return items, nil
}

// ReleaseSelfStock 下单失败时把已占用库存放回可用池。
func ReleaseSelfStock(orderNumber string) {
	d := db.Must()
	var gids []int
	if rows, e := d.Query("SELECT DISTINCT goods_id FROM self_stock WHERE order_number=? AND status='reserved'", orderNumber); e == nil {
		for rows.Next() {
			var gid int
			if rows.Scan(&gid) == nil && gid > 0 {
				gids = append(gids, gid)
			}
		}
		rows.Close()
	}
	_, _ = d.Exec(
		"UPDATE self_stock SET status='available', order_number='' WHERE order_number=? AND status='reserved'",
		orderNumber,
	)
	for _, gid := range gids {
		syncSelfProductStockCount(gid)
	}
}

// FinishSelfStock 订单落库成功后把占用标记为已售出。
func FinishSelfStock(orderNumber string) {
	_, _ = db.Must().Exec(
		"UPDATE self_stock SET status='sold', sold_at=? WHERE order_number=? AND status='reserved'",
		now(), orderNumber,
	)
}

// ImportSelfStockReader 流式读取文本卡密（一行一条）并分批事务写入。
// 自动剥离 UTF-8 BOM、拦截误传的二进制文件、过滤空行与同批次重复行。
func ImportSelfStockReader(goodsID int, r io.Reader, source, sourceID string) (int, int, error) {
	if goodsID <= 0 {
		return 0, 0, errors.New("缺少商品编号")
	}
	if sourceID == "" {
		sourceID = "batch-" + strconv.FormatInt(time.Now().UnixNano(), 10) + "-" + itoa(goodsID)
	}

	type pendingRow struct {
		line string
		idx  int
	}

	const chunkSize = 2000
	d := db.Must()
	seen := make(map[string]struct{})
	// 先把该商品库里已有的卡密内容载入去重集合：跨批次重复导入也跳过，
	// 避免同一份内容导多次在 self_stock 里堆出多份（source_id 每次都不同，
	// 唯一索引挡不住）。
	if rows, err := d.Query("SELECT content FROM self_stock WHERE goods_id=?", goodsID); err == nil {
		for rows.Next() {
			var c string
			if rows.Scan(&c) == nil {
				seen[c] = struct{}{}
			}
		}
		rows.Close()
	}
	chunk := make([]pendingRow, 0, 256)
	added, skipped := 0, 0

	flush := func(batch []pendingRow) error {
		if len(batch) == 0 {
			return nil
		}
		tx, e := d.Begin()
		if e != nil {
			return e
		}
		defer func() { _ = tx.Rollback() }()

		ts := now()
		batchAdded, batchSkipped := 0, 0
		// 批量 multi-row INSERT：每 200 行一条语句（6 列 × 200 = 1200 参数）。
		// 以前是逐行 Exec —— 在远程 PG 上每行一次网络往返（约 75ms），
		// 几千行就要几分钟，直接把请求拖到超时。
		const insertBatch = 200
		for start := 0; start < len(batch); start += insertBatch {
			end := start + insertBatch
			if end > len(batch) {
				end = len(batch)
			}
			chunk := batch[start:end]

			var sb strings.Builder
			sb.WriteString("INSERT INTO self_stock(goods_id, content, status, source, source_id, created_at) VALUES ")
			args := make([]any, 0, len(chunk)*6)
			for i, item := range chunk {
				if i > 0 {
					sb.WriteByte(',')
				}
				sb.WriteString("(?,?,?,?,?,?)")
				args = append(args, goodsID, item.line, "available", source, sourceID+"-"+itoa(item.idx), ts)
			}
			sb.WriteString(" ON CONFLICT DO NOTHING")

			res, err := tx.Exec(sb.String(), args...)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			batchAdded += int(n)
			batchSkipped += len(chunk) - int(n)
		}
		if e := tx.Commit(); e != nil {
			return e
		}
		added += batchAdded
		skipped += batchSkipped
		return nil
	}

	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	lineIdx := 0
	for scanner.Scan() {
		raw := scanner.Text()
		if lineIdx == 0 {
			raw = strings.TrimPrefix(raw, "\xef\xbb\xbf")
		}
		curIdx := lineIdx
		lineIdx++

		if strings.IndexByte(raw, 0) >= 0 {
			return added, skipped, errors.New("检测到二进制内容，请上传 UTF-8 编码的 .txt 或 .csv 纯文本文件")
		}
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if _, dup := seen[line]; dup {
			skipped++
			continue
		}
		seen[line] = struct{}{}
		chunk = append(chunk, pendingRow{line: line, idx: curIdx})
		if len(chunk) >= chunkSize {
			if e := flush(chunk); e != nil {
				syncSelfProductStockCount(goodsID)
				return added, skipped, e
			}
			chunk = chunk[:0]
		}
	}
	if e := scanner.Err(); e != nil {
		syncSelfProductStockCount(goodsID)
		if errors.Is(e, bufio.ErrTooLong) {
			return added, skipped, errors.New("单行卡密长度超过 2MB 上限，请检查文件格式")
		}
		return added, skipped, e
	}
	if e := flush(chunk); e != nil {
		syncSelfProductStockCount(goodsID)
		return added, skipped, e
	}
	syncSelfProductStockCount(goodsID)
	return added, skipped, nil
}

// ImportSelfStock 批量导入卡密，一行一条。
// 重复内容会被跳过：同一批次内去重，跨批次也按 content 去重（已存在的直接跳过）。
func ImportSelfStock(goodsID int, content []string, source, sourceID string) (int, int) {
	if len(content) == 0 {
		return 0, 0
	}
	added, skipped, _ := ImportSelfStockReader(goodsID, strings.NewReader(strings.Join(content, "\n")), source, sourceID)
	return added, skipped
}

// ListSelfStock 返回某商品的库存（默认最新 200 条）。
func ListSelfStock(goodsID, limit int) []model.SelfStock {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, e := db.Must().Query(
		"SELECT id, goods_id, content, status, order_number, source, source_id, created_at, sold_at FROM self_stock WHERE goods_id=? ORDER BY id DESC LIMIT ?",
		goodsID, limit,
	)
	if e != nil {
		return nil
	}
	defer rows.Close()
	out := []model.SelfStock{}
	for rows.Next() {
		var it model.SelfStock
		if rows.Scan(&it.ID, &it.GoodsID, &it.Content, &it.Status, &it.OrderNumber,
			&it.Source, &it.SourceID, &it.CreatedAt, &it.SoldAt) == nil {
			out = append(out, it)
		}
	}
	return out
}

// ListSelfStockPaged 分页查询自营卡密，供后台卡密管理使用。
// goodsID 为 0 时跨全部自营商品查询；status 为空表示不限状态。
func ListSelfStockPaged(goodsID int, status, keyword string, page, pageSize int) ([]map[string]any, int) {
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 20
	}
	where := []string{"1=1"}
	args := []any{}
	if goodsID > 0 {
		where = append(where, "s.goods_id = ?")
		args = append(args, goodsID)
	}
	if status != "" && status != "all" {
		where = append(where, "s.status = ?")
		args = append(args, status)
	}
	if kw := strings.TrimSpace(keyword); kw != "" {
		where = append(where, "(s.content LIKE ? OR s.order_number LIKE ?)")
		like := "%" + kw + "%"
		args = append(args, like, like)
	}
	cond := strings.Join(where, " AND ")
	d := db.Must()

	var total int
	if e := d.QueryRow("SELECT COUNT(*) FROM self_stock s WHERE "+cond, args...).Scan(&total); e != nil {
		return []map[string]any{}, 0
	}

	sqlArgs := append(append([]any{}, args...), pageSize, (page-1)*pageSize)
	rows, e := d.Query(`SELECT s.id, s.goods_id, COALESCE(p.name,''), s.content, s.status,
		s.order_number, s.source, s.created_at, s.sold_at
		FROM self_stock s LEFT JOIN products p ON p.goods_id = s.goods_id
		WHERE `+cond+` ORDER BY s.id DESC LIMIT ? OFFSET ?`, sqlArgs...)
	if e != nil {
		return []map[string]any{}, total
	}
	defer rows.Close()
	out := []map[string]any{}
	for rows.Next() {
		var (
			id, gid, createdAt, soldAt int
			goodsName, content, st     string
			orderNumber, source        string
		)
		if rows.Scan(&id, &gid, &goodsName, &content, &st, &orderNumber, &source,
			&createdAt, &soldAt) != nil {
			continue
		}
		out = append(out, map[string]any{
			"id":          id,
			"goodsId":     gid,
			"goodsName":   goodsName,
			"content":     content,
			"status":      st,
			"orderNumber": orderNumber,
			"source":      source,
			"createdAt":   createdAt,
			"soldAt":      soldAt,
		})
	}
	return out, total
}

// DeleteSelfStock 删除一条未售出（或已作废）的库存，并同步商品库存冗余计数。
func DeleteSelfStock(goodsID, id int) bool {
	res, e := db.Must().Exec(
		"DELETE FROM self_stock WHERE id=? AND goods_id=? AND status IN ('available','voided')", id, goodsID,
	)
	if e != nil {
		return false
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		syncSelfProductStockCount(goodsID)
		return true
	}
	return false
}

// DeleteSelfStockBatch 事务内批量删除未售出（或已作废）的卡密，支持指定商品或跨全部自营商品（goodsID == 0）。
func DeleteSelfStockBatch(goodsID int, ids []int) (int, []int) {
	if len(ids) == 0 {
		return 0, nil
	}
	tx, e := db.Must().Begin()
	if e != nil {
		return 0, nil
	}
	defer func() { _ = tx.Rollback() }()

	gidsMap := make(map[int]struct{})
	deleted := 0
	for _, id := range ids {
		if id <= 0 {
			continue
		}
		var gid int
		if goodsID > 0 {
			gid = goodsID
		} else {
			_ = tx.QueryRow("SELECT goods_id FROM self_stock WHERE id=?", id).Scan(&gid)
		}
		var res interface{ RowsAffected() (int64, error) }
		var err error
		if goodsID > 0 {
			res, err = tx.Exec("DELETE FROM self_stock WHERE id=? AND goods_id=? AND status IN ('available','voided')", id, goodsID)
		} else {
			res, err = tx.Exec("DELETE FROM self_stock WHERE id=? AND status IN ('available','voided')", id)
		}
		if err != nil {
			continue
		}
		if n, _ := res.RowsAffected(); n > 0 {
			deleted++
			if gid > 0 {
				gidsMap[gid] = struct{}{}
			}
		}
	}
	if tx.Commit() != nil {
		return 0, nil
	}
	affected := make([]int, 0, len(gidsMap))
	for gid := range gidsMap {
		syncSelfProductStockCount(gid)
		affected = append(affected, gid)
	}
	return deleted, affected
}

// itoa 避免再引入 strconv（本文件只用一个转换）。
func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var b [20]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

// ExportSelfProductsCSV 导出自营商品清单（含可用/已售库存），供对账与备份。
//
// ids 非空时只导出这些商品（后台勾选导出）。
func ExportSelfProductsCSV(ids []int) string {
	where := "p.fulfillment='self'"
	args := []any{}
	if len(ids) > 0 {
		where += " AND p.goods_id IN (" + placeholders(len(ids)) + ")"
		for _, id := range ids {
			args = append(args, id)
		}
	}
	rows, e := db.Must().Query(`
		SELECT p.goods_id, COALESCE(NULLIF(p.custom_name,''), p.name),
		       p.final_price, p.cost_price, p.enabled,
		       (SELECT COUNT(*) FROM self_stock s WHERE s.goods_id=p.goods_id AND s.status='available'),
		       (SELECT COUNT(*) FROM self_stock s WHERE s.goods_id=p.goods_id AND s.status='sold'),
		       p.updated_at
		FROM products p
		WHERE `+where+`
		ORDER BY p.goods_id`, args...)
	if e != nil {
		return "goods_id,name,final_price,cost_price,enabled,stock_available,stock_sold,updated_at\n"
	}
	defer rows.Close()
	var b strings.Builder
	b.WriteString("goods_id,name,final_price,cost_price,enabled,stock_available,stock_sold,updated_at\n")
	for rows.Next() {
		var (
			gid, enabled, avail, sold int
			name                      string
			final, cost               float64
			updated                   int64
		)
		if rows.Scan(&gid, &name, &final, &cost, &enabled, &avail, &sold, &updated) != nil {
			continue
		}
		b.WriteString(csvRow([]string{
			strconvItoa(gid), name, TrimFloat(final), TrimFloat(cost),
			boolTo01(enabled == 1), strconvItoa(avail), strconvItoa(sold), tsString(&updated),
		}))
		b.WriteString("\n")
	}
	return b.String()
}

// selfStockExportWhere 拼导出用的筛选条件，与列表页口径一致。
func selfStockExportWhere(goodsID int, status, keyword string, ids []int) (string, []any) {
	where := []string{"1=1"}
	args := []any{}
	if len(ids) > 0 {
		where = append(where, "s.id IN ("+placeholders(len(ids))+")")
		for _, id := range ids {
			args = append(args, id)
		}
	}
	if goodsID > 0 {
		where = append(where, "s.goods_id = ?")
		args = append(args, goodsID)
	}
	if status != "" && status != "all" {
		where = append(where, "s.status = ?")
		args = append(args, status)
	}
	if kw := strings.TrimSpace(keyword); kw != "" {
		where = append(where, "(s.content LIKE ? OR s.order_number LIKE ?)")
		like := "%" + kw + "%"
		args = append(args, like, like)
	}
	return strings.Join(where, " AND "), args
}

// ExportSelfStockContents 导出卡密原文：纯文本、一行一个，不带商品名/状态等列。
//
// 这是分发卡密最常用的形态（直接拿去发用户，或用别的工具批量处理）。
func ExportSelfStockContents(goodsID int, status, keyword string, ids []int) string {
	cond, args := selfStockExportWhere(goodsID, status, keyword, ids)
	rows, e := db.Must().Query(
		`SELECT s.content FROM self_stock s WHERE `+cond+` ORDER BY s.id ASC`, args...)
	if e != nil {
		return ""
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var content string
		if rows.Scan(&content) != nil {
			continue
		}
		// 卡密里若带换行会破坏「一行一个」，压成空格
		content = strings.ReplaceAll(strings.ReplaceAll(content, "\r", " "), "\n", " ")
		content = strings.TrimSpace(content)
		if content == "" {
			continue
		}
		b.WriteString(content)
		b.WriteString("\n")
	}
	return b.String()
}

// ExportAndDeleteSelfStock 导出符合筛选条件的卡密原文，并删除其中未售出的（available）。
// 已售出 / 锁定中的不删。返回导出文本和删除条数。
//
// 在同一个事务里「查 + 删」，避免导出后新卖出的卡密被误删。
func ExportAndDeleteSelfStock(goodsID int, status, keyword string, ids []int) (string, int) {
	cond, args := selfStockExportWhere(goodsID, status, keyword, ids)
	d := db.Must()
	tx, e := d.Begin()
	if e != nil {
		return "", 0
	}
	defer func() { _ = tx.Rollback() }()

	rows, e := tx.Query(`SELECT s.id, s.content, s.status FROM self_stock s WHERE `+cond+` ORDER BY s.id ASC`, args...)
	if e != nil {
		return "", 0
	}
	var b strings.Builder
	var delIDs []int
	for rows.Next() {
		var id int
		var content, st string
		if rows.Scan(&id, &content, &st) != nil {
			continue
		}
		content = strings.ReplaceAll(strings.ReplaceAll(content, "\r", " "), "\n", " ")
		content = strings.TrimSpace(content)
		if content == "" {
			continue
		}
		b.WriteString(content)
		b.WriteString("\n")
		if st == "available" {
			delIDs = append(delIDs, id)
		}
	}
	rows.Close()

	deleted := 0
	const delBatch = 500
	for i := 0; i < len(delIDs); i += delBatch {
		end := i + delBatch
		if end > len(delIDs) {
			end = len(delIDs)
		}
		chunk := delIDs[i:end]
		q := "DELETE FROM self_stock WHERE status='available' AND id IN (" + placeholders(len(chunk)) + ")"
		a := make([]any, len(chunk))
		for j, v := range chunk {
			a[j] = v
		}
		res, err := tx.Exec(q, a...)
		if err != nil {
			return "", 0
		}
		if n, _ := res.RowsAffected(); n > 0 {
			deleted += int(n)
		}
	}
	if tx.Commit() != nil {
		return "", 0
	}
	if goodsID > 0 {
		syncSelfProductStockCount(goodsID)
	}
	return b.String(), deleted
}

// boolTo01 把布尔转成 CSV 里的 0/1，方便 Excel 筛选。
func boolTo01(v bool) string {
	if v {
		return "1"
	}
	return "0"
}
