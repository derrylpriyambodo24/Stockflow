// Package store holds all SQL. Concurrency rule: stock is only ever changed with a
// guarded single-statement UPDATE (never SELECT-then-UPDATE).
package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const LowStockThreshold = 10

// Error is a typed, HTTP-mappable error.
type Error struct {
	Status  int
	Code    string
	Message string
	Extra   map[string]any
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func validation(msgs []string) *Error {
	return &Error{400, "VALIDATION_ERROR", strings.Join(msgs, "; "), map[string]any{"messages": msgs}}
}
func notFound(what string) *Error { return &Error{404, "NOT_FOUND", what + " not found", nil} }
func insufficient(sku string, avail int) *Error {
	x := map[string]any{"available": avail}
	msg := fmt.Sprintf("insufficient stock: %d available", avail)
	if sku != "" {
		x["sku"] = sku
		msg = fmt.Sprintf("insufficient stock for %s: %d available", sku, avail)
	}
	return &Error{409, "INSUFFICIENT_STOCK", msg, x}
}

func isPgCode(err error, code string) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == code
}

type Store struct{ db *pgxpool.Pool }

func New(db *pgxpool.Pool) *Store { return &Store{db} }

// ---------- products ----------

type Product struct {
	ID             int        `json:"id"`
	SKU            string     `json:"sku"`
	Name           string     `json:"name"`
	Price          int        `json:"price"`
	Stock          int        `json:"stock"`
	IsActive       bool       `json:"is_active"`
	CreatedAt      time.Time  `json:"created_at"`
	LastMovementAt *time.Time `json:"last_movement_at"` // derived: max(stock_movements.created_at)
}

type ProductInput struct {
	SKU      string `json:"sku"`
	Name     string `json:"name"`
	Price    *int   `json:"price"`
	IsActive *bool  `json:"is_active"`
}

func (in *ProductInput) validate() []string {
	var m []string
	in.SKU, in.Name = strings.TrimSpace(in.SKU), strings.TrimSpace(in.Name)
	if in.SKU == "" {
		m = append(m, "sku is required")
	}
	if in.Name == "" {
		m = append(m, "name is required")
	}
	if in.Price == nil || *in.Price < 0 {
		m = append(m, "price must be an integer >= 0")
	}
	return m
}

type scanner interface{ Scan(dest ...any) error }

const productSelect = `SELECT p.id,p.sku,p.name,p.price,p.stock,p.is_active,p.created_at,
 (SELECT max(m.created_at) FROM stock_movements m WHERE m.product_id=p.id) FROM products p`

func scanProduct(r scanner) (Product, error) {
	var p Product
	err := r.Scan(&p.ID, &p.SKU, &p.Name, &p.Price, &p.Stock, &p.IsActive, &p.CreatedAt, &p.LastMovementAt)
	return p, err
}

func (s *Store) ListProducts(ctx context.Context, search, status string, page, limit int) ([]Product, int, error) {
	where, args := "WHERE true", []any{}
	if search != "" {
		esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(search)
		args = append(args, "%"+esc+"%")
		where += fmt.Sprintf(" AND (p.sku ILIKE $%[1]d OR p.name ILIKE $%[1]d)", len(args))
	}
	switch status {
	case "active":
		where += " AND p.is_active"
	case "inactive":
		where += " AND NOT p.is_active"
	case "low":
		where += fmt.Sprintf(" AND p.stock <= %d", LowStockThreshold)
	}
	var total int
	if err := s.db.QueryRow(ctx, "SELECT count(*) FROM products p "+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	args = append(args, limit, (page-1)*limit)
	rows, err := s.db.Query(ctx, fmt.Sprintf("%s %s ORDER BY p.id LIMIT $%d OFFSET $%d", productSelect, where, len(args)-1, len(args)), args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Product{}
	for rows.Next() {
		p, err := scanProduct(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, p)
	}
	return out, total, rows.Err()
}

func (s *Store) GetProduct(ctx context.Context, id int) (*Product, error) {
	p, err := scanProduct(s.db.QueryRow(ctx, productSelect+" WHERE p.id=$1", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("product")
	}
	return &p, err
}

func (s *Store) CreateProduct(ctx context.Context, in ProductInput) (*Product, error) {
	if m := in.validate(); len(m) > 0 {
		return nil, validation(m)
	}
	active := in.IsActive == nil || *in.IsActive
	var id int
	err := s.db.QueryRow(ctx, `INSERT INTO products (sku,name,price,is_active) VALUES ($1,$2,$3,$4) RETURNING id`,
		in.SKU, in.Name, *in.Price, active).Scan(&id)
	if isPgCode(err, "23505") {
		return nil, &Error{409, "SKU_EXISTS", "sku already exists", nil}
	}
	if err != nil {
		return nil, err
	}
	return s.GetProduct(ctx, id)
}

func (s *Store) UpdateProduct(ctx context.Context, id int, in ProductInput) (*Product, error) {
	if m := in.validate(); len(m) > 0 {
		return nil, validation(m)
	}
	tag, err := s.db.Exec(ctx, `UPDATE products SET sku=$1,name=$2,price=$3,is_active=COALESCE($4,is_active) WHERE id=$5`,
		in.SKU, in.Name, *in.Price, in.IsActive, id)
	if isPgCode(err, "23505") {
		return nil, &Error{409, "SKU_EXISTS", "sku already exists", nil}
	}
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, notFound("product")
	}
	return s.GetProduct(ctx, id)
}

func (s *Store) DeleteProduct(ctx context.Context, id int) error {
	hasHistory := &Error{409, "PRODUCT_HAS_HISTORY", "product has movement history and cannot be deleted", nil}
	var sku string
	if err := s.db.QueryRow(ctx, `SELECT sku FROM products WHERE id=$1`, id).Scan(&sku); errors.Is(err, pgx.ErrNoRows) {
		return notFound("product")
	} else if err != nil {
		return err
	}
	var has bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM stock_movements WHERE product_id=$1)
		OR EXISTS(SELECT 1 FROM sales_order_items WHERE sku=$2)`, id, sku).Scan(&has); err != nil {
		return err
	}
	if has {
		return hasHistory
	}
	if _, err := s.db.Exec(ctx, `DELETE FROM products WHERE id=$1`, id); isPgCode(err, "23503") {
		return hasHistory // a movement appeared concurrently; the FK protects us
	} else if err != nil {
		return err
	}
	return nil
}

// ---------- stock movements ----------

type Movement struct {
	ID        int       `json:"id"`
	ProductID int       `json:"product_id"`
	Type      string    `json:"type"`
	Qty       int       `json:"qty"`
	Note      *string   `json:"note"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *Store) AdjustStock(ctx context.Context, id int, typ string, qty int, note string) (*Product, error) {
	var m []string
	if typ != "in" && typ != "out" {
		m = append(m, `type must be "in" or "out"`)
	}
	if qty <= 0 {
		m = append(m, "qty must be an integer > 0")
	}
	if len(m) > 0 {
		return nil, validation(m)
	}
	delta := qty
	if typ == "out" {
		delta = -qty
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var stock int
	// the guard lives inside the UPDATE: concurrent overdraw is impossible
	err = tx.QueryRow(ctx, `UPDATE products SET stock = stock + $1 WHERE id=$2 AND stock + $1 >= 0 RETURNING stock`, delta, id).Scan(&stock)
	if errors.Is(err, pgx.ErrNoRows) {
		var avail int
		if e := tx.QueryRow(ctx, `SELECT stock FROM products WHERE id=$1`, id).Scan(&avail); errors.Is(e, pgx.ErrNoRows) {
			return nil, notFound("product")
		} else if e != nil {
			return nil, e
		}
		return nil, insufficient("", avail)
	} else if err != nil {
		return nil, err
	}
	var n *string
	if strings.TrimSpace(note) != "" {
		n = &note
	}
	if _, err := tx.Exec(ctx, `INSERT INTO stock_movements (product_id,type,qty,note) VALUES ($1,$2,$3,$4)`, id, typ, qty, n); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.GetProduct(ctx, id)
}

func (s *Store) ListMovements(ctx context.Context, id int) ([]Movement, error) {
	if _, err := s.GetProduct(ctx, id); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(ctx, `SELECT id,product_id,type,qty,note,created_at FROM stock_movements
		WHERE product_id=$1 ORDER BY created_at DESC, id DESC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Movement{}
	for rows.Next() {
		var m Movement
		if err := rows.Scan(&m.ID, &m.ProductID, &m.Type, &m.Qty, &m.Note, &m.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ---------- orders ----------

type OrderItemInput struct {
	SKU string `json:"sku"`
	Qty int    `json:"qty"`
}
type OrderItem struct {
	SKU       string `json:"sku"`
	Qty       int    `json:"qty"`
	UnitPrice int    `json:"unit_price"`
}
type Order struct {
	ID          int         `json:"id"`
	Customer    string      `json:"customer"`
	Status      string      `json:"status"`
	Total       int         `json:"total"`
	CreatedAt   time.Time   `json:"created_at"`
	CancelledAt *time.Time  `json:"cancelled_at"`
	Items       []OrderItem `json:"items,omitempty"`
}

func (s *Store) CreateOrder(ctx context.Context, customer string, in []OrderItemInput) (*Order, error) {
	customer = strings.TrimSpace(customer)
	var msgs []string
	if customer == "" {
		msgs = append(msgs, "customer is required")
	}
	if len(in) == 0 {
		msgs = append(msgs, "items must not be empty")
	}
	seen := map[string]bool{}
	items := make([]OrderItem, 0, len(in))
	for i, it := range in {
		sku := strings.TrimSpace(it.SKU)
		switch {
		case sku == "":
			msgs = append(msgs, fmt.Sprintf("items[%d]: sku is required", i))
		case seen[sku]:
			msgs = append(msgs, "duplicate sku in order: "+sku)
		}
		seen[sku] = true
		if it.Qty <= 0 {
			msgs = append(msgs, fmt.Sprintf("items[%d] (%s): qty must be > 0", i, sku))
		}
		items = append(items, OrderItem{SKU: sku, Qty: it.Qty}) // price is never taken from the client
	}
	if len(msgs) > 0 {
		return nil, validation(msgs)
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	// 1) validate every sku before any write
	skus := make([]string, 0, len(items))
	for _, it := range items {
		skus = append(skus, it.SKU)
	}
	rows, err := tx.Query(ctx, `SELECT sku,is_active FROM products WHERE sku = ANY($1)`, skus)
	if err != nil {
		return nil, err
	}
	active := map[string]bool{}
	for rows.Next() {
		var sku string
		var a bool
		if err := rows.Scan(&sku, &a); err != nil {
			rows.Close()
			return nil, err
		}
		active[sku] = a
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, it := range items {
		if a, ok := active[it.SKU]; !ok {
			msgs = append(msgs, "unknown sku: "+it.SKU)
		} else if !a {
			msgs = append(msgs, "product is inactive: "+it.SKU)
		}
	}
	if len(msgs) > 0 {
		return nil, validation(msgs)
	}

	// 2) atomic decrement. Sorted by sku => consistent lock order => no deadlocks between orders.
	slices.SortFunc(items, func(a, b OrderItem) int { return strings.Compare(a.SKU, b.SKU) })
	o := Order{Customer: customer, Status: "CREATED"}
	if err := tx.QueryRow(ctx, `INSERT INTO sales_orders (customer,total) VALUES ($1,0) RETURNING id,created_at`, customer).Scan(&o.ID, &o.CreatedAt); err != nil {
		return nil, err
	}
	for i := range items {
		it := &items[i]
		var pid int
		err := tx.QueryRow(ctx, `UPDATE products SET stock = stock - $1 WHERE sku=$2 AND stock >= $1 RETURNING id, price`,
			it.Qty, it.SKU).Scan(&pid, &it.UnitPrice)
		if errors.Is(err, pgx.ErrNoRows) {
			var avail int
			if e := tx.QueryRow(ctx, `SELECT stock FROM products WHERE sku=$1`, it.SKU).Scan(&avail); e != nil {
				return nil, e
			}
			return nil, insufficient(it.SKU, avail) // deferred Rollback undoes earlier items
		} else if err != nil {
			return nil, err
		}
		o.Total += it.Qty * it.UnitPrice
		if _, err := tx.Exec(ctx, `INSERT INTO stock_movements (product_id,type,qty,note) VALUES ($1,'out',$2,$3)`,
			pid, it.Qty, fmt.Sprintf("Sales order #%d", o.ID)); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO sales_order_items (order_id,sku,qty,unit_price) VALUES ($1,$2,$3,$4)`,
			o.ID, it.SKU, it.Qty, it.UnitPrice); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE sales_orders SET total=$1 WHERE id=$2`, o.Total, o.ID); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	o.Items = items
	return &o, nil
}

func (s *Store) GetOrder(ctx context.Context, id int) (*Order, error) {
	var o Order
	err := s.db.QueryRow(ctx, `SELECT id,customer,status,total,created_at,cancelled_at FROM sales_orders WHERE id=$1`, id).
		Scan(&o.ID, &o.Customer, &o.Status, &o.Total, &o.CreatedAt, &o.CancelledAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("order")
	} else if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(ctx, `SELECT sku,qty,unit_price FROM sales_order_items WHERE order_id=$1 ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	o.Items = []OrderItem{}
	for rows.Next() {
		var it OrderItem
		if err := rows.Scan(&it.SKU, &it.Qty, &it.UnitPrice); err != nil {
			return nil, err
		}
		o.Items = append(o.Items, it)
	}
	return &o, rows.Err()
}

func (s *Store) ListOrders(ctx context.Context) ([]Order, error) {
	rows, err := s.db.Query(ctx, `SELECT id,customer,status,total,created_at,cancelled_at FROM sales_orders ORDER BY id DESC LIMIT 50`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Order{}
	for rows.Next() {
		var o Order
		if err := rows.Scan(&o.ID, &o.Customer, &o.Status, &o.Total, &o.CreatedAt, &o.CancelledAt); err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func (s *Store) CancelOrder(ctx context.Context, id int) (*Order, error) {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	var status string
	// the row lock serialises concurrent cancels: the second one sees CANCELLED
	if err := tx.QueryRow(ctx, `SELECT status FROM sales_orders WHERE id=$1 FOR UPDATE`, id).Scan(&status); errors.Is(err, pgx.ErrNoRows) {
		return nil, notFound("order")
	} else if err != nil {
		return nil, err
	}
	if status == "CANCELLED" {
		return nil, &Error{409, "ORDER_ALREADY_CANCELLED", "order is already cancelled", nil}
	}
	rows, err := tx.Query(ctx, `SELECT sku,qty FROM sales_order_items WHERE order_id=$1 ORDER BY sku`, id)
	if err != nil {
		return nil, err
	}
	var items []OrderItemInput
	for rows.Next() {
		var it OrderItemInput
		if err := rows.Scan(&it.SKU, &it.Qty); err != nil {
			rows.Close()
			return nil, err
		}
		items = append(items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, it := range items {
		var pid int
		if err := tx.QueryRow(ctx, `UPDATE products SET stock = stock + $1 WHERE sku=$2 RETURNING id`, it.Qty, it.SKU).Scan(&pid); err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO stock_movements (product_id,type,qty,note) VALUES ($1,'in',$2,$3)`,
			pid, it.Qty, fmt.Sprintf("Cancelled order #%d", id)); err != nil {
			return nil, err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE sales_orders SET status='CANCELLED', cancelled_at=now() WHERE id=$1`, id); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return s.GetOrder(ctx, id)
}

// ---------- summary ----------

type Summary struct {
	TotalProducts  int   `json:"total_products"`
	ActiveProducts int   `json:"active_products"`
	StockValue     int64 `json:"stock_value"`
	LowStock       int   `json:"low_stock"`
}

func (s *Store) Summary(ctx context.Context) (*Summary, error) {
	var r Summary
	err := s.db.QueryRow(ctx, fmt.Sprintf(`SELECT count(*), count(*) FILTER (WHERE is_active),
		COALESCE(sum(price::bigint*stock),0), count(*) FILTER (WHERE stock <= %d) FROM products`, LowStockThreshold)).
		Scan(&r.TotalProducts, &r.ActiveProducts, &r.StockValue, &r.LowStock)
	return &r, err
}
