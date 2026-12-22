package store

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"strconv"
	"strings"

	"hstore/backend/internal/db"
	"hstore/backend/internal/model"
)

// NormalizeCode 把用户输入的兑换码规整成 XXXX-XXXX-XXXX-XXXX。
// 允许大小写混写、带或不带分隔符、前后有空格；其他字符一律丢弃。
//
// 也兼容早期的 12 位（XXXX-XXXX-XXXX）兑换码：线上仍有 1200+ 张旧码在流通，
// 它们同样是合法凭证，不能被规整坏。长度既不是 12 也不是 16 时原样返回，
// 交给调用方按其他含义处理（比如订单号）。
func NormalizeCode(raw string) string {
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
		// 旧一代兑换码，保持 12 位，不硬凑成 16 位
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

const codeCharset = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

// RandomRedeemCode 生成 XXXX-XXXX-XXXX-XXXX 形式的兑换码。
func RandomRedeemCode() string {
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	out := make([]byte, 0, 19)
	for i := 0; i < 16; i++ {
		if i > 0 && i%4 == 0 {
			out = append(out, '-')
		}
		out = append(out, codeCharset[int(buf[i])%len(codeCharset)])
	}
	return string(out)
}

const codeSelect = `SELECT rc.id, rc.code, rc.face_value, rc.goods_id, rc.goods_count, rc.order_number,
	rc.status, rc.used_by, rc.used_at, rc.redeeming_at, rc.start_at, rc.end_at, rc.created_at, COALESCE(p.name,'')
	FROM redeem_codes rc LEFT JOIN products p ON p.goods_id = rc.goods_id`

func scanCode(sc interface{ Scan(...any) error }) (model.RedeemCode, error) {
	var c model.RedeemCode
	var goodsID, usedBy sql.NullInt64
	var usedAt, redeemingAt, startAt, endAt sql.NullInt64
	e := sc.Scan(&c.ID, &c.Code, &c.FaceValue, &goodsID, &c.GoodsCount, &c.OrderNumber,
		&c.Status, &usedBy, &usedAt, &redeemingAt, &startAt, &endAt, &c.CreatedAt, &c.GoodsName)
	if goodsID.Valid {
		v := int(goodsID.Int64)
		c.GoodsID = &v
	}
	if usedBy.Valid {
		v := int(usedBy.Int64)
		c.UsedBy = &v
	}
	if usedAt.Valid {
		v := usedAt.Int64
		c.UsedAt = &v
	}
	if redeemingAt.Valid {
		v := redeemingAt.Int64
		c.RedeemingAt = &v
	}
	if startAt.Valid {
		v := startAt.Int64
		c.StartAt = &v
	}
	if endAt.Valid {
		v := endAt.Int64
		c.EndAt = &v
	}
	return c, e
}

// CodeFilter 是兑换码筛选条件。
type CodeFilter struct {
	Status    string
	Keyword   string
	UsedBy    int
	Kind      string // balance | product
	GoodsID   int    // >0 时只查该商品的兑换码
	BatchID   int64  // >0 时只查该批次的兑换码
	StartFrom int64  // >0 时只查创建时间 >= 该毫秒值
	StartTo   int64  // >0 时只查创建时间 <= 该毫秒值
}

func buildCodeWhere(f CodeFilter) (string, []any) {
	var where []string
	var args []any
	if f.Status != "" && f.Status != "all" {
		where = append(where, "rc.status = ?")
		args = append(args, f.Status)
	}
	if f.Keyword != "" {
		where = append(where, "(rc.code LIKE ? OR rc.order_number LIKE ? OR p.name LIKE ?)")
		kw := strings.ToUpper(f.Keyword)
		args = append(args, "%"+kw+"%", "%"+kw+"%", "%"+f.Keyword+"%")
	}
	if f.UsedBy > 0 {
		where = append(where, "rc.used_by = ?")
		args = append(args, f.UsedBy)
	}
	if f.Kind == "product" {
		where = append(where, "rc.goods_id IS NOT NULL")
	}
	if f.Kind == "balance" {
		where = append(where, "rc.goods_id IS NULL")
	}
	if f.GoodsID > 0 {
		where = append(where, "rc.goods_id = ?")
		args = append(args, f.GoodsID)
	}
	if f.BatchID > 0 {
		where = append(where, "rc.batch_id = ?")
		args = append(args, f.BatchID)
	}
	if f.StartFrom > 0 {
		where = append(where, "rc.created_at >= ?")
		args = append(args, f.StartFrom)
	}
	if f.StartTo > 0 {
		where = append(where, "rc.created_at <= ?")
		args = append(args, f.StartTo)
	}
	if len(where) == 0 {
		return "", args
	}
	return "WHERE " + strings.Join(where, " AND "), args
}

// CreateCodesInput 是生成兑换码入参。
type CreateCodesInput struct {
	FaceValue  float64
	GoodsID    *int
	GoodsCount int
	Count      int
	StartAt    *int64
	EndAt      *int64
}

// nextBatchID 返回一个单调递增的批次号（毫秒时间戳，并保证大于现有最大批次）。
// 同一次生成请求内的所有兑换码共用一个批次号，便于事后按批管理。
func nextBatchID() int64 {
	ts := now()
	var max int64
	_ = db.Must().QueryRow("SELECT COALESCE(MAX(batch_id), 0) FROM redeem_codes").Scan(&max)
	if ts <= max {
		return max + 1
	}
	return ts
}

// CreateCodesBatch 批量生成兑换码，返回批次号与本批生成的码值。
func CreateCodesBatch(in CreateCodesInput) (int64, []string) {
	d := db.Must()
	count := in.Count
	if count < 1 {
		count = 1
	}
	if count > 100000 {
		count = 100000
	}
	faceValue := in.FaceValue
	if in.GoodsID != nil {
		faceValue = 0
	}
	goodsCount := in.GoodsCount
	if goodsCount < 1 {
		goodsCount = 1
	}
	batchID := nextBatchID()
	ts := now()
	codes := make([]string, 0, count)
	for guard := 0; len(codes) < count && guard < count*5; guard++ {
		var goods any
		if in.GoodsID != nil {
			goods = *in.GoodsID
		}
		code := RandomRedeemCode()
		res, e := d.Exec(`INSERT INTO redeem_codes(batch_id, code, face_value, goods_id, goods_count, status, start_at, end_at, created_at)
			VALUES(?, ?, ?, ?, ?, 'unused', ?, ?, ?) ON CONFLICT DO NOTHING`,
			batchID, code, faceValue, goods, goodsCount, in.StartAt, in.EndAt, ts)
		if e != nil {
			continue
		}
		if n, _ := res.RowsAffected(); n == 1 {
			codes = append(codes, code)
		}
	}
	return batchID, codes
}

// CreateCodes 批量生成兑换码，返回生成数量（保留原签名供内部调用）。
func CreateCodes(in CreateCodesInput) int {
	_, codes := CreateCodesBatch(in)
	return len(codes)
}

// ListCodes 兑换码分页列表。
func ListCodes(f CodeFilter, limit, offset int) []model.RedeemCode {
	if limit <= 0 {
		limit = 20
	}
	where, args := buildCodeWhere(f)
	rows, e := db.Must().Query(codeSelect+" "+where+" ORDER BY rc.id DESC LIMIT ? OFFSET ?", append(args, limit, offset)...)
	if e != nil {
		return []model.RedeemCode{}
	}
	defer rows.Close()
	out := []model.RedeemCode{}
	for rows.Next() {
		if c, e := scanCode(rows); e == nil {
			out = append(out, c)
		}
	}
	return out
}

// CountCodes 兑换码总数。
func CountCodes(f CodeFilter) int {
	where, args := buildCodeWhere(f)
	var c int
	_ = db.Must().QueryRow("SELECT COUNT(*) FROM redeem_codes rc LEFT JOIN products p ON p.goods_id = rc.goods_id "+where, args...).Scan(&c)
	return c
}

// ExportCodesCSV 导出兑换码 CSV。
func ExportCodesCSV(f CodeFilter) string {
	where, args := buildCodeWhere(f)
	rows, e := db.Must().Query(codeSelect+" "+where+" ORDER BY rc.id DESC", args...)
	if e != nil {
		return "code\n"
	}
	defer rows.Close()
	var b strings.Builder
	b.WriteString("code,kind,goods_id,goods_name,goods_count,face_value,order_number,status,used_by,used_at,start_at,end_at\n")
	for rows.Next() {
		c, e := scanCode(rows)
		if e != nil {
			continue
		}
		kind := "balance"
		goodsID := ""
		goodsCount := ""
		face := TrimFloat(c.FaceValue)
		if c.GoodsID != nil {
			kind = "product"
			goodsID = strconvItoa(*c.GoodsID)
			goodsCount = strconvItoa(c.GoodsCount)
			face = ""
		}
		usedBy := ""
		if c.UsedBy != nil {
			usedBy = strconvItoa(*c.UsedBy)
		}
		b.WriteString(csvRow([]string{
			c.Code, kind, goodsID, c.GoodsName, goodsCount, face, c.OrderNumber, c.Status, usedBy,
			tsString(c.UsedAt), tsString(c.StartAt), tsString(c.EndAt),
		}))
		b.WriteString("\n")
	}
	return b.String()
}

func csvRow(cells []string) string {
	out := make([]string, len(cells))
	for i, c := range cells {
		if strings.ContainsAny(c, ",\"\n") {
			c = `"` + strings.ReplaceAll(c, `"`, `""`) + `"`
		}
		out[i] = c
	}
	return strings.Join(out, ",")
}

func tsString(v *int64) string {
	if v == nil {
		return ""
	}
	return strconv.FormatInt(*v, 10)
}

// VoidCode 作废兑换码。
func VoidCode(id int) {
	_, _ = db.Must().Exec("UPDATE redeem_codes SET status = 'voided' WHERE id = ? AND status IN ('unused','redeeming')", id)
}

// DeleteCode 物理删除兑换码。
//
// 已使用的兑换码也允许删除：用户退款后必须彻底抹掉凭证，不能再用兑换码
// 或订单号查到该笔记录。删除时会级联清理它核销出来的订单与卡密，
// 否则「订单查询」仍能凭订单号/兑换码反查到内容。
//
// 核销中（redeeming）的码不删：可能正在向上游下单，删了会留下半截状态。
func DeleteCode(id int) bool {
	d := db.Must()
	tx, e := d.Begin()
	if e != nil {
		return false
	}
	defer func() { _ = tx.Rollback() }()

	var status, orderNumber string
	if e := tx.QueryRow("SELECT status, COALESCE(order_number,'') FROM redeem_codes WHERE id = ?", id).
		Scan(&status, &orderNumber); e != nil {
		return false
	}
	if status == "redeeming" {
		return false
	}

	res, e := tx.Exec("DELETE FROM redeem_codes WHERE id = ?", id)
	if e != nil {
		return false
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false
	}

	// 已核销的码会关联一笔订单，连同卡密一起删掉，避免还能查到
	if orderNumber != "" {
		if _, e := tx.Exec("DELETE FROM cards WHERE order_number = ?", orderNumber); e != nil {
			return false
		}
		if _, e := tx.Exec("DELETE FROM orders WHERE order_number = ?", orderNumber); e != nil {
			return false
		}
	}
	return tx.Commit() == nil
}

// VoidCodes 批量作废，返回实际作废数量。
func VoidCodes(ids []int) int {
	total := 0
	for _, id := range ids {
		res, e := db.Must().Exec(
			"UPDATE redeem_codes SET status = 'voided' WHERE id = ? AND status IN ('unused','redeeming')", id)
		if e != nil {
			continue
		}
		if n, _ := res.RowsAffected(); n > 0 {
			total++
		}
	}
	return total
}

// DeleteCodes 批量删除兑换码（含已使用的），返回实际删除数量。
// 已使用的会级联清理其订单与卡密，口径与 DeleteCode 一致。
func DeleteCodes(ids []int) int {
	total := 0
	for _, id := range ids {
		if DeleteCode(id) {
			total++
		}
	}
	return total
}

// VoidBatch 作废整批未使用的兑换码，返回实际作废数量。
func VoidBatch(batchID int64) int {
	if batchID <= 0 {
		return 0
	}
	res, e := db.Must().Exec(
		"UPDATE redeem_codes SET status = 'voided' WHERE batch_id = ? AND status IN ('unused','redeeming')", batchID)
	if e != nil {
		return 0
	}
	n, _ := res.RowsAffected()
	return int(n)
}

// DeleteBatch 删除整批中未使用/已作废的兑换码，返回实际删除数量。
// DeleteBatch 删除整批兑换码（含已使用的），返回实际删除数量。
// 已使用的逐个走 DeleteCode，连同订单与卡密一起清理。
func DeleteBatch(batchID int64) int {
	if batchID <= 0 {
		return 0
	}
	rows, e := db.Must().Query("SELECT id FROM redeem_codes WHERE batch_id = ?", batchID)
	if e != nil {
		return 0
	}
	ids := []int{}
	for rows.Next() {
		var id int
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	return DeleteCodes(ids)
}

// BatchSummary 是一个生成批次的汇总信息。
type BatchSummary struct {
	BatchID    int64   `json:"batchId"`
	Total      int     `json:"total"`
	Unused     int     `json:"unused"`
	Used       int     `json:"used"`
	Voided     int     `json:"voided"`
	Redeeming  int     `json:"redeeming"`
	FaceValue  float64 `json:"faceValue"`
	GoodsID    *int    `json:"goodsId"`
	GoodsName  string  `json:"goodsName"`
	GoodsCount int     `json:"goodsCount"`
	CreatedAt  int64   `json:"createdAt"`
}

// ListBatches 返回批次汇总列表（按批次号倒序）。
func ListBatches(limit, offset int) []BatchSummary {
	if limit <= 0 {
		limit = 20
	}
	rows, e := db.Must().Query(`SELECT rc.batch_id,
		COUNT(*),
		SUM(CASE WHEN rc.status = 'unused' THEN 1 ELSE 0 END),
		SUM(CASE WHEN rc.status = 'used' THEN 1 ELSE 0 END),
		SUM(CASE WHEN rc.status = 'voided' THEN 1 ELSE 0 END),
		SUM(CASE WHEN rc.status = 'redeeming' THEN 1 ELSE 0 END),
		MAX(rc.face_value), MAX(rc.goods_id), MAX(rc.goods_count), MAX(rc.created_at),
		COALESCE(MAX(p.name), '')
		FROM redeem_codes rc LEFT JOIN products p ON p.goods_id = rc.goods_id
		WHERE rc.batch_id > 0
		GROUP BY rc.batch_id
		ORDER BY rc.batch_id DESC
		LIMIT ? OFFSET ?`, limit, offset)
	if e != nil {
		return []BatchSummary{}
	}
	defer rows.Close()
	out := []BatchSummary{}
	for rows.Next() {
		var b BatchSummary
		var goodsID sql.NullInt64
		if e := rows.Scan(&b.BatchID, &b.Total, &b.Unused, &b.Used, &b.Voided, &b.Redeeming,
			&b.FaceValue, &goodsID, &b.GoodsCount, &b.CreatedAt, &b.GoodsName); e != nil {
			continue
		}
		if goodsID.Valid {
			v := int(goodsID.Int64)
			b.GoodsID = &v
		}
		out = append(out, b)
	}
	return out
}

// CountBatches 批次总数。
func CountBatches() int {
	var c int
	_ = db.Must().QueryRow("SELECT COUNT(DISTINCT batch_id) FROM redeem_codes WHERE batch_id > 0").Scan(&c)
	return c
}

// ListCodeGoodsIDs 返回兑换码实际关联到的商品 ID（去重、倒序）。
// 用做列表页商品筛选下拉的候选集：只列真正有兑换码的商品，
// 避免下拉里出现一堆从未被引用过的商品。
func ListCodeGoodsIDs() []int {
	rows, e := db.Must().Query(`SELECT DISTINCT goods_id FROM redeem_codes
		WHERE goods_id IS NOT NULL AND goods_id > 0
		ORDER BY goods_id DESC`)
	if e != nil {
		return []int{}
	}
	defer rows.Close()
	out := []int{}
	for rows.Next() {
		var id int
		if rows.Scan(&id) == nil {
			out = append(out, id)
		}
	}
	return out
}

// ListProductsByGoodsIDs 按 goods_id 批量取商品展示信息（名称/现价）。
// 用于把 ListCodeGoodsIDs 的结果补全为下拉选项：商品已被删除但
// 兑换码还留着时，仍给一个可读选项，否则没法按该商品筛选。
func ListProductsByGoodsIDs(ids []int) []model.Product {
	if len(ids) == 0 {
		return []model.Product{}
	}
	out := make([]model.Product, 0, len(ids))
	for _, id := range ids {
		if p := GetProduct(id); p != nil {
			out = append(out, *p)
			continue
		}
		out = append(out, model.Product{
			GoodsID: id,
			Name:    "商品 " + strconvItoa(id) + "（已下架）",
		})
	}
	return out
}

// UpdateCodeGoods 修改未使用兑换码关联的商品。
// goodsID 为 nil 表示改成面值码（需提供 faceValue > 0）。
// 返回是否更新成功。
func UpdateCodeGoods(id int, goodsID *int, faceValue float64, goodsCount int) bool {
	var res sql.Result
	var e error
	if goodsID != nil {
		if goodsCount < 1 {
			goodsCount = 1
		}
		res, e = db.Must().Exec(
			"UPDATE redeem_codes SET goods_id = ?, goods_count = ?, face_value = 0 WHERE id = ? AND status IN ('unused','voided')",
			*goodsID, goodsCount, id)
	} else {
		if faceValue <= 0 {
			return false
		}
		res, e = db.Must().Exec(
			"UPDATE redeem_codes SET goods_id = NULL, goods_count = 0, face_value = ? WHERE id = ? AND status IN ('unused','voided')",
			faceValue, id)
	}
	if e != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}

// UpdateCodesInput 是批量修改兑换码时可改的字段。
// 指针为 nil 表示「这一项不改」，因此「清空有效期」单独用 ClearDates 表达。
type UpdateCodesInput struct {
	IDs        []int    `json:"ids,omitempty"`        // 非空时只改这些 id（仍受状态限制）
	GoodsID    *int     `json:"goodsId,omitempty"`    // 改为该商品码（面值归零）
	GoodsCount *int     `json:"goodsCount,omitempty"` // 每码兑换件数
	FaceValue  *float64 `json:"faceValue,omitempty"`  // 改为面值码（与 GoodsID 互斥）
	StartAt    *int64   `json:"startAt,omitempty"`    // 生效时间（毫秒）
	EndAt      *int64   `json:"endAt,omitempty"`      // 截止时间（毫秒）
	ClearDates bool     `json:"clearDates,omitempty"` // true = 清空生效/截止时间（永久有效）
}

// HasChanges 判断这次提交是否真的要改点什么。
func (in UpdateCodesInput) HasChanges() bool {
	return in.GoodsID != nil || in.FaceValue != nil || in.GoodsCount != nil ||
		in.StartAt != nil || in.EndAt != nil || in.ClearDates
}

// updatableClause 是「允许被批量修改」的状态范围：
// 已使用 / 核销中的码必须保留原关联，否则会破坏订单追溯链。
const updatableClause = "status IN ('unused','voided')"

func placeholders(n int) string {
	if n <= 0 {
		return "NULL"
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// codeFilterSubQuery 把筛选条件编译成「选出目标 id」的子查询。
// 用子查询而不是 UPDATE ... JOIN，是因为 SQLite 不支持 UPDATE 带 JOIN，
// 而关键词筛选需要联 products 表按商品名匹配。
func codeFilterSubQuery(f CodeFilter) (string, []any) {
	where, args := buildCodeWhere(f)
	return "SELECT rc.id FROM redeem_codes rc LEFT JOIN products p ON p.goods_id = rc.goods_id " + where, args
}

// CountUpdatableCodes 统计筛选条件下「可修改」的兑换码数量（未使用 / 已作废）。
// 界面上要在批量修改前告诉管理员到底会改到多少张。
func CountUpdatableCodes(f CodeFilter) int {
	sub, args := codeFilterSubQuery(f)
	var c int
	_ = db.Must().QueryRow("SELECT COUNT(*) FROM redeem_codes WHERE "+updatableClause+" AND id IN ("+sub+")", args...).Scan(&c)
	return c
}

// UpdateCodesByFilter 按筛选条件批量修改兑换码，返回实际修改数量。
// 只改「未使用 / 已作废」的码：已使用与核销中的码保留原关联以便追溯。
func UpdateCodesByFilter(f CodeFilter, in UpdateCodesInput) (int, error) {
	if !in.HasChanges() {
		return 0, errors.New("请选择要修改的内容")
	}
	if in.GoodsID != nil && in.FaceValue != nil {
		return 0, errors.New("不能同时改为商品码和面值码")
	}
	if in.GoodsID != nil && *in.GoodsID <= 0 {
		return 0, errors.New("关联商品不存在")
	}
	if in.FaceValue != nil && *in.FaceValue <= 0 {
		return 0, errors.New("面值必须大于 0")
	}
	if in.GoodsCount != nil && *in.GoodsCount < 1 {
		return 0, errors.New("每码兑换件数必须大于 0")
	}
	if in.ClearDates && (in.StartAt != nil || in.EndAt != nil) {
		return 0, errors.New("不能同时清空和设置有效期")
	}
	if in.StartAt != nil && in.EndAt != nil && *in.StartAt > *in.EndAt {
		return 0, errors.New("开始时间不能晚于结束时间")
	}

	sets := make([]string, 0, 6)
	args := make([]any, 0, 8)
	if in.GoodsID != nil {
		count := 1
		if in.GoodsCount != nil {
			count = *in.GoodsCount
		}
		sets = append(sets, "goods_id = ?", "goods_count = ?", "face_value = 0")
		args = append(args, *in.GoodsID, count)
	} else if in.FaceValue != nil {
		sets = append(sets, "goods_id = NULL", "goods_count = 0", "face_value = ?")
		args = append(args, *in.FaceValue)
	} else if in.GoodsCount != nil {
		sets = append(sets, "goods_count = ?")
		args = append(args, *in.GoodsCount)
	}
	if in.StartAt != nil {
		sets = append(sets, "start_at = ?")
		args = append(args, *in.StartAt)
	}
	if in.EndAt != nil {
		sets = append(sets, "end_at = ?")
		args = append(args, *in.EndAt)
	}
	if in.ClearDates {
		sets = append(sets, "start_at = NULL", "end_at = NULL")
	}

	sub, wargs := codeFilterSubQuery(f)
	args = append(args, wargs...)
	clauses := []string{updatableClause, "id IN (" + sub + ")"}
	if len(in.IDs) > 0 {
		clauses = append(clauses, "id IN ("+placeholders(len(in.IDs))+")")
		for _, id := range in.IDs {
			args = append(args, id)
		}
	}
	res, e := db.Must().Exec(
		"UPDATE redeem_codes SET "+strings.Join(sets, ", ")+" WHERE "+strings.Join(clauses, " AND "), args...)
	if e != nil {
		return 0, errors.New("批量修改失败，请稍后重试")
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// GetCodeByID 按 id 取兑换码。
func GetCodeByID(id int) *model.RedeemCode {
	row := db.Must().QueryRow(codeSelect+" WHERE rc.id = ?", id)
	c, e := scanCode(row)
	if e != nil {
		return nil
	}
	return &c
}

// GetCodeByCode 按码值取兑换码。
func GetCodeByCode(code string) *model.RedeemCode {
	row := db.Must().QueryRow(codeSelect+" WHERE rc.code = ?", NormalizeCode(code))
	c, e := scanCode(row)
	if e != nil {
		return nil
	}
	return &c
}

// CodeByOrder 按订单号反查兑换码。
func CodeByOrder(orderNumber string) *model.RedeemCode {
	if orderNumber == "" {
		return nil
	}
	row := db.Must().QueryRow(codeSelect+" WHERE rc.order_number = ? LIMIT 1", orderNumber)
	c, e := scanCode(row)
	if e != nil {
		return nil
	}
	return &c
}

// ClaimCode 原子占用兑换码（unused / 超时的 redeeming → redeeming）。
func ClaimCode(id, uid int, lockMS int64) bool {
	ts := now()
	res, e := db.Must().Exec(`UPDATE redeem_codes SET status = 'redeeming', used_by = ?, redeeming_at = ?
		WHERE id = ? AND (status = 'unused' OR (status = 'redeeming' AND (redeeming_at IS NULL OR redeeming_at < ?)))`,
		uid, ts, id, ts-lockMS)
	if e != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}

// ReleaseCode 回滚占用（兑换失败时）。
func ReleaseCode(id int) {
	_, _ = db.Must().Exec("UPDATE redeem_codes SET status = 'unused', used_by = NULL, redeeming_at = NULL WHERE id = ? AND status = 'redeeming'", id)
}

// FinishCode 核销完成，记录订单号。
// orderNumber 应与 PlaceOrder 落库的业务单号一致；兑换码核销单两者都是兑换码本身。
func FinishCode(id int, orderNumber string) {
	_, _ = db.Must().Exec("UPDATE redeem_codes SET status = 'used', used_at = ?, order_number = ?, redeeming_at = NULL WHERE id = ?",
		now(), orderNumber, id)
}

// UseBalanceCode 核销面值码（占用 + 置为已用）。
func UseBalanceCode(id, uid int) bool {
	res, e := db.Must().Exec("UPDATE redeem_codes SET status = 'used', used_by = ?, used_at = ? WHERE id = ? AND status = 'unused'",
		uid, now(), id)
	if e != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}

// RedeemBalanceCode 在同一事务内完成「占用面值码 + 余额入账 + 写账本」，
// 避免出现「码已用但未到账」的中间态。
func RedeemBalanceCode(id, uid int, faceValue float64) (bool, float64) {
	d := db.Must()
	tx, e := d.Begin()
	if e != nil {
		return false, 0
	}
	defer func() { _ = tx.Rollback() }()

	res, e := tx.Exec("UPDATE redeem_codes SET status = 'used', used_by = ?, used_at = ? WHERE id = ? AND status = 'unused'",
		uid, now(), id)
	if e != nil {
		return false, 0
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return false, 0
	}

	var before float64
	if e := tx.QueryRow("SELECT balance FROM users WHERE uid = ?", uid).Scan(&before); e != nil {
		return false, 0
	}
	after := round4(before + faceValue)
	if _, e := tx.Exec("UPDATE users SET balance = ?, updated_at = ? WHERE uid = ?", after, now(), uid); e != nil {
		return false, 0
	}
	if _, e := tx.Exec(`INSERT INTO ledger(uid, type, amount, balance_before, balance_after, order_number, code, operator_id, remark, created_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)`,
		uid, "redeem", round4(faceValue), before, after, "", "", nil, "兑换码核销", now()); e != nil {
		return false, 0
	}
	if e := tx.Commit(); e != nil {
		return false, 0
	}
	return true, after
}

// ===== 防刷 =====

const failWindowMS = 60_000
const failLimit = 5

// RecentFailureCount 一分钟内失败次数。
func RecentFailureCount(uid int) int {
	var c int
	_ = db.Must().QueryRow("SELECT COUNT(*) FROM redeem_failures WHERE uid = ? AND created_at > ?", uid, now()-failWindowMS).Scan(&c)
	return c
}

// RecordFailure 记录一次失败。
func RecordFailure(uid int) {
	_, _ = db.Must().Exec("INSERT INTO redeem_failures(uid, created_at) VALUES(?, ?)", uid, now())
}

// ClearFailures 清空失败记录。
func ClearFailures(uid int) {
	_, _ = db.Must().Exec("DELETE FROM redeem_failures WHERE uid = ?", uid)
}

// FailLimit 返回失败次数上限。
func FailLimit() int { return failLimit }
