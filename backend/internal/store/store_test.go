package store_test

// Integration tests against the docker-compose Postgres:
//   TEST_DATABASE_URL=postgres://stockflow:stockflow@localhost:5432/stockflow?sslmode=disable go test -race ./...

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"stockflow/internal/store"
)

func setup(t *testing.T) (*store.Store, *pgxpool.Pool) {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return store.New(pool), pool
}

func newProduct(t *testing.T, s *store.Store, stock int) *store.Product {
	t.Helper()
	ctx := context.Background()
	price := 1000
	p, err := s.CreateProduct(ctx, store.ProductInput{SKU: fmt.Sprintf("T-%d", time.Now().UnixNano()), Name: "test", Price: &price})
	if err != nil {
		t.Fatal(err)
	}
	if stock > 0 {
		if p, err = s.AdjustStock(ctx, p.ID, "in", stock, "seed"); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func movementCount(t *testing.T, pool *pgxpool.Pool, pid int) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM stock_movements WHERE product_id=$1`, pid).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestInsufficientStockWritesNothing(t *testing.T) {
	s, pool := setup(t)
	ctx := context.Background()
	a, b := newProduct(t, s, 5), newProduct(t, s, 1)
	var ordersBefore int
	pool.QueryRow(ctx, `SELECT count(*) FROM sales_orders`).Scan(&ordersBefore)
	movA := movementCount(t, pool, a.ID)

	_, err := s.CreateOrder(ctx, "cust", []store.OrderItemInput{{SKU: a.SKU, Qty: 2}, {SKU: b.SKU, Qty: 3}})
	var se *store.Error
	if !errors.As(err, &se) || se.Status != 409 || se.Code != "INSUFFICIENT_STOCK" || se.Extra["sku"] != b.SKU || se.Extra["available"] != 1 {
		t.Fatalf("want 409 INSUFFICIENT_STOCK for %s/1, got %v", b.SKU, err)
	}
	ga, _ := s.GetProduct(ctx, a.ID)
	gb, _ := s.GetProduct(ctx, b.ID)
	if ga.Stock != 5 || gb.Stock != 1 {
		t.Fatalf("stock changed: a=%d b=%d", ga.Stock, gb.Stock)
	}
	var ordersAfter int
	pool.QueryRow(ctx, `SELECT count(*) FROM sales_orders`).Scan(&ordersAfter)
	if ordersAfter != ordersBefore || movementCount(t, pool, a.ID) != movA {
		t.Fatal("rows were written despite rejection")
	}
}

func TestHappyPathWritesMovementAndStock(t *testing.T) {
	s, pool := setup(t)
	ctx := context.Background()
	p := newProduct(t, s, 10)
	before := movementCount(t, pool, p.ID)
	o, err := s.CreateOrder(ctx, "cust", []store.OrderItemInput{{SKU: p.SKU, Qty: 4}})
	if err != nil {
		t.Fatal(err)
	}
	if o.Total != 4000 || o.Items[0].UnitPrice != 1000 {
		t.Fatalf("server-side total wrong: %+v", o)
	}
	g, _ := s.GetProduct(ctx, p.ID)
	if g.Stock != 6 || movementCount(t, pool, p.ID) != before+1 {
		t.Fatalf("stock=%d movements=%d", g.Stock, movementCount(t, pool, p.ID))
	}
	if _, err := s.CancelOrder(ctx, o.ID); err != nil {
		t.Fatal(err)
	}
	if g, _ = s.GetProduct(ctx, p.ID); g.Stock != 10 {
		t.Fatalf("stock not restored: %d", g.Stock)
	}
	var se *store.Error
	if _, err := s.CancelOrder(ctx, o.ID); !errors.As(err, &se) || se.Status != 409 {
		t.Fatalf("want 409 on double cancel, got %v", err)
	}
}

func TestConcurrentOrdersNeverOversell(t *testing.T) {
	s, _ := setup(t)
	ctx := context.Background()
	p := newProduct(t, s, 10)
	var ok, rejected atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := s.CreateOrder(ctx, "c", []store.OrderItemInput{{SKU: p.SKU, Qty: 1}}); err == nil {
				ok.Add(1)
			} else {
				rejected.Add(1)
			}
		}()
	}
	wg.Wait()
	g, _ := s.GetProduct(ctx, p.ID)
	if ok.Load() != 10 || rejected.Load() != 30 || g.Stock != 0 {
		t.Fatalf("ok=%d rejected=%d stock=%d", ok.Load(), rejected.Load(), g.Stock)
	}
}
