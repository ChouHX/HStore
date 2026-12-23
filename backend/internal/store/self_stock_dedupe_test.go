package store

import (
	"strings"
	"testing"

	"hstore/backend/internal/db"
)

// 跨批次重复导入同样内容时，已存在的卡密要被跳过（不能越导越多）。
func TestImportSelfStockCrossBatchDedupe(t *testing.T) {
	const goodsID = 900777
	_, _ = db.Must().Exec("DELETE FROM self_stock WHERE goods_id=?", goodsID)
	t.Cleanup(func() { _, _ = db.Must().Exec("DELETE FROM self_stock WHERE goods_id=?", goodsID) })

	added, skipped := ImportSelfStock(goodsID, []string{"DUP-A", "DUP-B"}, "test", "")
	if added != 2 || skipped != 0 {
		t.Fatalf("首次导入 = %d/%d，期望 2/0", added, skipped)
	}

	// 第二次导入：2 条重复 + 1 条新的
	added, skipped = ImportSelfStock(goodsID, []string{"DUP-A", "DUP-B", "DUP-C"}, "test", "")
	if added != 1 || skipped != 2 {
		t.Fatalf("重复导入 = %d/%d，期望 1/2", added, skipped)
	}
	if got := SelfStockCount(goodsID); got != 3 {
		t.Fatalf("库存应为 3，实际 %d", got)
	}
}

// 导出并删除：只删未售出的，已售出的保留。
func TestExportAndDeleteSelfStockKeepsSold(t *testing.T) {
	const goodsID = 900778
	_, _ = db.Must().Exec("DELETE FROM self_stock WHERE goods_id=?", goodsID)
	t.Cleanup(func() { _, _ = db.Must().Exec("DELETE FROM self_stock WHERE goods_id=?", goodsID) })

	ImportSelfStock(goodsID, []string{"EXP-1", "EXP-2", "EXP-3"}, "test", "")
	// 把 EXP-3 标成已售出
	if _, e := db.Must().Exec(
		"UPDATE self_stock SET status='sold', order_number='TEST-ORDER' WHERE goods_id=? AND content='EXP-3'",
		goodsID); e != nil {
		t.Fatal(e)
	}

	text, deleted := ExportAndDeleteSelfStock(goodsID, "", "", nil)
	if deleted != 2 {
		t.Fatalf("应删除 2 条 available，实际 %d", deleted)
	}
	if !strings.Contains(text, "EXP-3") || !strings.Contains(text, "EXP-1") {
		t.Fatalf("导出文本应包含全部 3 条，实际: %q", text)
	}
	if got := SelfStockCount(goodsID); got != 0 {
		t.Fatalf("删除后可用库存应为 0，实际 %d", got)
	}
	// 已售出的那条还在
	var sold int
	if e := db.Must().QueryRow(
		"SELECT COUNT(*) FROM self_stock WHERE goods_id=? AND status='sold'", goodsID).Scan(&sold); e != nil {
		t.Fatal(e)
	}
	if sold != 1 {
		t.Fatalf("已售出的卡密应保留 1 条，实际 %d", sold)
	}
}

// 大批量导入走 multi-row 分片（每 200 行一条 INSERT），计数与去重都要正确。
func TestImportSelfStockLargeBatchMultiRow(t *testing.T) {
	const goodsID = 900779
	_, _ = db.Must().Exec("DELETE FROM self_stock WHERE goods_id=?", goodsID)
	t.Cleanup(func() { _, _ = db.Must().Exec("DELETE FROM self_stock WHERE goods_id=?", goodsID) })

	lines := make([]string, 0, 450)
	for i := 0; i < 450; i++ {
		lines = append(lines, "BULK-"+itoa(i))
	}
	added, skipped := ImportSelfStock(goodsID, lines, "test", "")
	if added != 450 || skipped != 0 {
		t.Fatalf("批量导入 = %d/%d，期望 450/0", added, skipped)
	}
	if got := SelfStockCount(goodsID); got != 450 {
		t.Fatalf("库存应为 450，实际 %d", got)
	}
	// 再导一次全部应跳过
	added, skipped = ImportSelfStock(goodsID, lines, "test", "")
	if added != 0 || skipped != 450 {
		t.Fatalf("重复导入 = %d/%d，期望 0/450", added, skipped)
	}
}
