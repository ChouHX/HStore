package httpapi

import (
	"mime/multipart"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"hstore/backend/internal/imagecache"
	"hstore/backend/internal/service"
	"hstore/backend/internal/store"
)

// ===== 自营商品 =====

// handleAdminSelfProducts 列出全部自营商品（含已下架）。
func (a *API) handleAdminSelfProducts(w http.ResponseWriter, r *http.Request) {
	if requireAdmin(w, r) == nil {
		return
	}
	items := store.ListSelfProducts()
	// 外链图片一律换成 /api/img/ 本地代理地址，否则前端会因 http 开头而丢弃不显示。
	for _, it := range items {
		if v, _ := it["imgUrl"].(string); v != "" {
			it["imgUrl"] = imagecache.LocalURL(v)
		}
	}
	ok(w, map[string]any{"items": items, "total": len(items)})
}

type selfProductBody struct {
	GoodsID     int     `json:"goodsId"`
	Name        string  `json:"name"`
	Price       float64 `json:"price"`
	CostPrice   float64 `json:"costPrice"`
	Description string  `json:"description"`
	ImageURL    string  `json:"imgUrl"`
	Enabled     *bool   `json:"enabled"`
}

// handleAdminSelfProductsPost 新建 / 编辑 / 删除自营商品。
func (a *API) handleAdminSelfProductsPost(w http.ResponseWriter, r *http.Request) {
	admin := requireAdmin(w, r)
	if admin == nil {
		return
	}
	var raw struct {
		Action string            `json:"action"`
		Items  []selfProductBody `json:"items"`
		selfProductBody
	}
	if e := readJSON(r, &raw); e != nil {
		fail(w, http.StatusBadRequest, "参数错误")
		return
	}
	enabled := raw.Enabled == nil || *raw.Enabled

	switch raw.Action {
	case "create":
		goodsID, e := store.CreateSelfProduct(store.SelfProductInput{
			GoodsID:     raw.GoodsID,
			Name:        raw.Name,
			Price:       raw.Price,
			CostPrice:   raw.CostPrice,
			Description: raw.Description,
			ImageURL:    raw.ImageURL,
			Enabled:     enabled,
		})
		if e != nil {
			fail(w, http.StatusBadRequest, e.Error())
			return
		}
		store.WriteAudit(&admin.UID, "self_product_create", "product", itoa(goodsID),
			nil, map[string]any{"name": raw.Name, "price": raw.Price}, "新建自营商品")
		ok(w, map[string]any{"goodsId": goodsID})

	case "update":
		if raw.GoodsID == 0 {
			fail(w, http.StatusBadRequest, "缺少商品编号")
			return
		}
		e := store.UpdateSelfProduct(store.SelfProductInput{
			GoodsID:     raw.GoodsID,
			Name:        raw.Name,
			Price:       raw.Price,
			CostPrice:   raw.CostPrice,
			Description: raw.Description,
			ImageURL:    raw.ImageURL,
			Enabled:     enabled,
		})
		if e != nil {
			fail(w, http.StatusBadRequest, e.Error())
			return
		}
		store.WriteAudit(&admin.UID, "self_product_update", "product", itoa(raw.GoodsID),
			nil, map[string]any{"name": raw.Name, "price": raw.Price}, "编辑自营商品")
		ok(w, nil)

	case "delete":
		if raw.GoodsID == 0 {
			fail(w, http.StatusBadRequest, "缺少商品编号")
			return
		}
		deleted, e := store.DeleteSelfProduct(raw.GoodsID)
		if e != nil {
			fail(w, http.StatusBadRequest, e.Error())
			return
		}
		store.WriteAudit(&admin.UID, "self_product_delete", "product", itoa(raw.GoodsID),
			nil, map[string]any{"deleted": deleted}, "删除自营商品")
		msg := ""
		if !deleted {
			msg = "该商品已有历史订单，已改为下架处理"
		}
		ok(w, map[string]any{"deleted": deleted, "message": msg})

	case "toggle":
		if raw.GoodsID == 0 {
			fail(w, http.StatusBadRequest, "缺少商品编号")
			return
		}
		store.SetProductsEnabled([]int{raw.GoodsID}, enabled)
		store.WriteAudit(&admin.UID, "self_product_toggle", "product", itoa(raw.GoodsID),
			nil, map[string]any{"enabled": enabled}, "自营商品上下架")
		ok(w, nil)

	default:
		fail(w, http.StatusBadRequest, "未知操作")
	}
}

// ===== 自营卡密 =====

// handleAdminSelfExport 导出自营数据。
//
//	kind=stocks   → 纯文本 txt，一行一个卡密原文（不含商品名等列）
//	kind=products → CSV 商品清单（含库存、售价，供对账）
//
// 筛选参数与列表页一致（goodsId/status/keyword），导出的是全部匹配行而非当前页；
// 传了 ids（逗号分隔）时只导出勾选的那几条（后台「导出选中」）。
func (a *API) handleAdminSelfExport(w http.ResponseWriter, r *http.Request) {
	if requireAdmin(w, r) == nil {
		return
	}
	q := r.URL.Query()
	kind := strings.TrimSpace(q.Get("kind"))
	ids := queryIntList(r, "ids")

	// 卡密导出：纯文本，一行一个
	if kind == "stocks" {
		goodsID, _ := strconv.Atoi(q.Get("goodsId"))
		body := store.ExportSelfStockContents(goodsID, q.Get("status"), q.Get("keyword"), ids)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="self-stocks.txt"`)
		_, _ = w.Write([]byte(body))
		return
	}

	body := store.ExportSelfProductsCSV(ids)
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="self-products.csv"`)
	// BOM 让 Excel 正确识别 UTF-8（商品名里有中文）
	_, _ = w.Write([]byte("\uFEFF" + body))
}

// handleAdminSelfExportDelete 导出卡密并删除其中未售出的（available）。
// 返回纯文本（一行一个），删除条数放在 X-Deleted-Count 响应头。
func (a *API) handleAdminSelfExportDelete(w http.ResponseWriter, r *http.Request) {
	admin := requireAdmin(w, r)
	if admin == nil {
		return
	}
	var body struct {
		GoodsID int    `json:"goodsId"`
		Status  string `json:"status"`
		Keyword string `json:"keyword"`
		IDs     []int  `json:"ids"`
	}
	if e := readJSON(r, &body); e != nil {
		fail(w, http.StatusBadRequest, "参数错误")
		return
	}
	text, deleted := store.ExportAndDeleteSelfStock(body.GoodsID, body.Status, body.Keyword, body.IDs)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="self-stocks.txt"`)
	w.Header().Set("X-Deleted-Count", strconv.Itoa(deleted))
	_, _ = w.Write([]byte(text))
	store.WriteAudit(&admin.UID, "self_stock_export_delete", "product", itoa(body.GoodsID),
		nil, map[string]any{"deleted": deleted}, "导出并删除自营卡密")
}

// handleAdminSelfStocks 分页查看自营卡密。
// 不带 goodsId 时返回全部自营商品的卡密。
func (a *API) handleAdminSelfStocks(w http.ResponseWriter, r *http.Request) {
	if requireAdmin(w, r) == nil {
		return
	}
	q := r.URL.Query()
	goodsID, _ := strconv.Atoi(q.Get("goodsId"))
	status := strings.TrimSpace(q.Get("status"))
	keyword := strings.TrimSpace(q.Get("keyword"))
	page, _ := strconv.Atoi(q.Get("page"))
	pageSize, _ := strconv.Atoi(q.Get("pageSize"))
	if page < 1 {
		page = 1
	}
	if pageSize <= 0 || pageSize > 200 {
		pageSize = 20
	}
	items, total := store.ListSelfStockPaged(goodsID, status, keyword, page, pageSize)
	ok(w, map[string]any{"items": items, "total": total, "page": page, "pageSize": pageSize})
}

// handleAdminSelfStocksPost 导入 / 删除自营卡密。
func (a *API) handleAdminSelfStocksPost(w http.ResponseWriter, r *http.Request) {
	admin := requireAdmin(w, r)
	if admin == nil {
		return
	}
	var body struct {
		Action  string `json:"action"`
		GoodsID int    `json:"goodsId"`
		Content string `json:"content"`
		StockID int    `json:"stockId"`
		IDs     []int  `json:"ids"`
	}
	if e := readJSON(r, &body); e != nil {
		fail(w, http.StatusBadRequest, "参数错误")
		return
	}

	switch body.Action {
	case "import":
		if body.GoodsID == 0 {
			fail(w, http.StatusBadRequest, "请选择自营商品")
			return
		}
		if strings.TrimSpace(body.Content) == "" {
			fail(w, http.StatusBadRequest, "卡密内容不能为空")
			return
		}
		if p := store.GetProduct(body.GoodsID); p == nil {
			fail(w, http.StatusBadRequest, "商品不存在")
			return
		}
		lines := strings.Split(strings.ReplaceAll(body.Content, "\r\n", "\n"), "\n")
		added, skipped := store.ImportSelfStock(body.GoodsID, lines, "admin", "")
		service.CheckSelfStockLow(body.GoodsID)
		store.WriteAudit(&admin.UID, "self_stock_import", "product", itoa(body.GoodsID),
			nil, map[string]any{"added": added, "skipped": skipped}, "导入自营卡密")
		ok(w, map[string]any{
			"added":      added,
			"skipped":    skipped,
			"stockCount": store.SelfStockCount(body.GoodsID),
		})

	case "delete":
		if body.GoodsID == 0 || body.StockID == 0 {
			fail(w, http.StatusBadRequest, "缺少商品编号或卡密 ID")
			return
		}
		if !store.DeleteSelfStock(body.GoodsID, body.StockID) {
			fail(w, http.StatusBadRequest, "卡密不存在或已售出，无法删除")
			return
		}
		service.CheckSelfStockLow(body.GoodsID)
		store.WriteAudit(&admin.UID, "self_stock_delete", "self_stock", itoa(body.StockID),
			nil, nil, "删除自营卡密")
		ok(w, map[string]any{"stockCount": store.SelfStockCount(body.GoodsID)})

	case "batchDelete":
		if len(body.IDs) == 0 {
			fail(w, http.StatusBadRequest, "未选择卡密")
			return
		}
		n, affected := store.DeleteSelfStockBatch(body.GoodsID, body.IDs)
		for _, gid := range affected {
			service.CheckSelfStockLow(gid)
		}
		store.WriteAudit(&admin.UID, "self_stock_delete", "self_stock", joinIDs(body.IDs),
			nil, map[string]any{"deleted": n}, "批量删除自营卡密")
		stockCount := 0
		if body.GoodsID > 0 {
			stockCount = store.SelfStockCount(body.GoodsID)
		}
		ok(w, map[string]any{"deleted": n, "stockCount": stockCount})

	default:
		fail(w, http.StatusBadRequest, "未知操作")
	}
}

var allowedSelfStockExts = map[string]bool{
	"":     true,
	".txt": true,
	".csv": true,
	".tsv": true,
	".log": true,
	".dat": true,
}

// handleAdminSelfStocksUpload 接收管理员上传的卡密文本文件（multipart/form-data），在后端流式解析并分批入库。
func (a *API) handleAdminSelfStocksUpload(w http.ResponseWriter, r *http.Request) {
	admin := requireAdmin(w, r)
	if admin == nil {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<20)
	if e := r.ParseMultipartForm(8 << 20); e != nil {
		fail(w, http.StatusBadRequest, "文件解析失败，请上传不超过 32MB 的文本卡密文件")
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	goodsID, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("goodsId")))
	if goodsID <= 0 {
		fail(w, http.StatusBadRequest, "请先选择自营商品")
		return
	}
	if store.GetProduct(goodsID) == nil {
		fail(w, http.StatusBadRequest, "商品不存在")
		return
	}

	files := append([]*multipart.FileHeader{}, r.MultipartForm.File["files"]...)
	files = append(files, r.MultipartForm.File["file"]...)
	if len(files) == 0 {
		fail(w, http.StatusBadRequest, "请选择要上传的卡密文件（.txt / .csv）")
		return
	}

	for _, fh := range files {
		ext := strings.ToLower(filepath.Ext(fh.Filename))
		if !allowedSelfStockExts[ext] {
			fail(w, http.StatusBadRequest, "不支持的文件格式 "+ext+"，请上传 .txt 或 .csv 纯文本文件")
			return
		}
	}

	totalAdded, totalSkipped := 0, 0
	names := make([]string, 0, len(files))
	for _, fh := range files {
		f, e := fh.Open()
		if e != nil {
			fail(w, http.StatusBadRequest, "读取上传文件失败："+fh.Filename)
			return
		}
		added, skipped, importErr := store.ImportSelfStockReader(goodsID, f, "admin", "")
		_ = f.Close()
		totalAdded += added
		totalSkipped += skipped
		if importErr != nil {
			fail(w, http.StatusBadRequest, fh.Filename+"："+importErr.Error())
			return
		}
		names = append(names, fh.Filename)
	}

	enableSelf := strings.TrimSpace(r.FormValue("enableSelf"))
	if enableSelf == "1" || strings.EqualFold(enableSelf, "true") {
		_ = store.SetProductSelf(goodsID, true, 0)
	}
	service.CheckSelfStockLow(goodsID)
	store.WriteAudit(&admin.UID, "self_stock_upload", "product", itoa(goodsID),
		nil, map[string]any{"files": names, "added": totalAdded, "skipped": totalSkipped}, "文件导入自营卡密")

	ok(w, map[string]any{
		"added":      totalAdded,
		"skipped":    totalSkipped,
		"files":      len(files),
		"stockCount": store.SelfStockCount(goodsID),
	})
}
