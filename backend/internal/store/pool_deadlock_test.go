package store

import (
	"fmt"
	"testing"
	"time"

	"hstore/backend/internal/db"
)

// 回归测试：防止「游标未关闭时再向连接池借连接」导致的池自死锁复发。
// 原理：把 MaxOpenConns 压到 1，旧版 ListStoreProducts 在循环里调 SelfStockCount 再借连接，
// 只要 1 个请求就会 100% 卡死；新版库存由外层 SQL 一次算好，单连接也能正常返回。
func TestProductListSingleConnPoolNoDeadlock(t *testing.T) {
	pool := db.Must()
	prevMax := pool.Stats().MaxOpenConnections

	now := time.Now().UnixMilli()
	gids := []int{995101, 995102, 995103}
	for i, gid := range gids {
		_, err := pool.Exec(
			`INSERT INTO products(goods_id, name, platform, updated_at, stock_count, fulfillment, enabled, status, dir_ids)
			 VALUES(?,?, 'tianqi', ?, ?, ?, 1, 1, '[]')
			 ON CONFLICT(goods_id) DO UPDATE SET fulfillment=excluded.fulfillment, stock_count=excluded.stock_count, enabled=1, status=1`,
			gid, "死锁回归测试商品", now, 999, map[bool]string{true: "self", false: "upstream"}[i < 2],
		)
		if err != nil {
			t.Fatal(err)
		}
	}
	// gid1 3 条可用 + 1 条已售出；gid2 0 条可用；gid3 上游商品保持 stock_count=999
	for i := 0; i < 3; i++ {
		if _, err := pool.Exec(`INSERT INTO self_stock(goods_id, content, status, created_at) VALUES(?, ?, 'available', ?)`, gids[0], "acc-a", now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(`INSERT INTO self_stock(goods_id, content, status, created_at, sold_at) VALUES(?, 'acc-sold', 'sold', ?, ?)`, gids[0], now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(`INSERT INTO self_stock(goods_id, content, status, created_at) VALUES(?, 'sold-only', 'sold', ?)`, gids[1], now); err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() {
		pool.SetMaxOpenConns(prevMax)
		pool.SetMaxIdleConns(4)
		_, _ = pool.Exec("DELETE FROM self_stock WHERE goods_id IN (?,?,?)", gids[0], gids[1], gids[2])
		_, _ = pool.Exec("DELETE FROM products WHERE goods_id IN (?,?,?)", gids[0], gids[1], gids[2])
	})

	pool.SetMaxOpenConns(1)
	pool.SetMaxIdleConns(1)

	done := make(chan error, 1)
	go func() {
		items, _ := ListStoreProducts(StoreProductQuery{Page: 1, PageSize: 100})
		want := map[int]int{gids[0]: 3, gids[1]: 0, gids[2]: 999}
		found := 0
		for _, p := range items {
			if exp, ok := want[p.GoodsID]; ok {
				found++
				if p.StockCount != exp {
					done <- fmt.Errorf("商品 %d StockCount = %d，期望 %d", p.GoodsID, p.StockCount, exp)
					return
				}
			}
		}
		if found != 3 {
			done <- fmt.Errorf("测试商品只返回了 %d 个，期望 3 个", found)
			return
		}
		// 后台商品列表同样不能嵌套借连接
		_ = ListProductsAdmin(ProductFilter{Limit: 100})
		done <- nil
	}()

	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ListStoreProducts / ListProductsAdmin 在单连接池下超时：存在游标未关闭再借连接的死锁")
	}
}
