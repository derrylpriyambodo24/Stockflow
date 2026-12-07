# StockFlow

A small warehouse app: manage products, adjust stock, and record sales orders that consume stock.
Vertical slice: **PostgreSQL → Go API → React + TypeScript (Vite)**.

## Run it (≈ 3 minutes)

Prerequisites: Docker (running), Go ≥ 1.22, Node ≥ 18. Run each block in its own terminal.

```bash
# 1. Database: Postgres with schema + seed applied automatically on first start
docker compose up -d
docker compose ps            # wait until db is "healthy"

# 2. Backend -> http://localhost:8080   (go mod tidy creates go.sum on first run)
cd backend
go mod tidy
go run ./cmd/server

# 3. Frontend -> http://localhost:5173
cd frontend
npm install
npm run dev
```

Commands are shown one per line on purpose: they work in bash and in Windows PowerShell (no `&&`).
Reset to the seed data at any time: `docker compose down -v` then `docker compose up -d`.

Configuration: the backend reads `DATABASE_URL` (default
`postgres://stockflow:stockflow@localhost:5432/stockflow?sslmode=disable`) and `ADDR` (default `:8080`).

**Dev setup:** Vite proxies `/api/*` to `localhost:8080` (`frontend/vite.config.ts`), so the browser never makes
cross-origin calls. The backend also sends permissive CORS headers, so the API can be called from other origins in dev.

## Tests

```bash
# Backend (integration tests against the compose Postgres)
cd backend
# bash:        export TEST_DATABASE_URL='postgres://stockflow:stockflow@localhost:5432/stockflow?sslmode=disable'
# PowerShell:  $env:TEST_DATABASE_URL = "postgres://stockflow:stockflow@localhost:5432/stockflow?sslmode=disable"
go test -v ./...             # add -race where supported

# Frontend (Vitest: validation and pure logic)
cd frontend
npm test
```

Backend tests (they skip when `TEST_DATABASE_URL` is unset):
1. **Insufficient stock writes nothing:** a 2-item order where the second item is short returns 409
   `INSUFFICIENT_STOCK` (with `sku` + `available`); stock, movements and orders are unchanged.
2. **Happy path:** order writes the movements and decrements stock, total is computed server-side;
   cancel restores stock; a second cancel returns 409.
3. **Concurrency:** 40 goroutines order 1 unit each of a product with 10 in stock. Exactly 10 succeed,
   30 are rejected, and stock ends at exactly 0.

Note: I ran the tests **without `-race`** because the Go toolchain on my machine is `windows/386`,
where the race detector is not supported. The concurrency test still verifies the invariant (exact success count,
stock never negative); `go test -race ./...` is the first thing I would run on a supported setup.

## API

All errors use one envelope: `{"error":{"code":"...","message":"...", ...extra}}`.

| Method | Path | Notes |
|---|---|---|
| GET | `/api/products?search=&page=&limit=` | `{data, page, limit, total}`; search is case-insensitive on sku or name; each product has `last_movement_at` |
| POST | `/api/products` | 201; 400 on validation, 409 `SKU_EXISTS` |
| PUT | `/api/products/{id}` | 404 when missing |
| DELETE | `/api/products/{id}` | 204; 409 `PRODUCT_HAS_HISTORY` |
| POST | `/api/products/{id}/stock` | `{"type":"in"\|"out","qty":n,"note":""}`; 409 `INSUFFICIENT_STOCK` + `available` |
| GET | `/api/products/{id}/movements` | newest first, `{data}` |
| POST | `/api/orders` | 201 with items + unit prices + server total; 400 / 409 as below |
| POST | `/api/orders/{id}/cancel` | restores stock; 409 `ORDER_ALREADY_CANCELLED` |
| GET | `/api/orders/{id}` | order + items + status + total |

Extras beyond the contract (used by the UI): `GET /api/summary`, `GET /api/orders` (latest 50), and an optional
`status=active|inactive|low` filter on `GET /api/products`.

### curl examples

```bash
curl 'localhost:8080/api/products?search=ssd&page=1&limit=5'
curl -X POST localhost:8080/api/products -d '{"sku":"X-1","name":"Test","price":10000}'
curl -X POST localhost:8080/api/products/1/stock -d '{"type":"in","qty":5,"note":"restock"}'
curl -X POST localhost:8080/api/products/1/stock -d '{"type":"out","qty":9999}'      # 409 INSUFFICIENT_STOCK + available
curl localhost:8080/api/products/1/movements
curl -X POST localhost:8080/api/orders -d '{"customer":"Budi","items":[{"sku":"KB-001","qty":2},{"sku":"MS-001","qty":1}]}'
curl -X POST localhost:8080/api/orders -d '{"customer":"Budi","items":[{"sku":"WC-1080","qty":999}]}'   # 409 with sku + available
curl -X POST localhost:8080/api/orders -d '{"customer":"","items":[]}'               # 400 with messages
curl -X POST localhost:8080/api/orders/1/cancel                                       # run twice: second is 409
curl -X DELETE localhost:8080/api/products/1                                          # 409 PRODUCT_HAS_HISTORY
```
On Windows PowerShell use `curl.exe` and escape JSON quotes, or use any HTTP client.

## Design decisions

- **Concurrency safety lives in SQL.** Stock changes only through a guarded single-statement
  `UPDATE products SET stock = stock - $qty WHERE sku = $sku AND stock >= $qty RETURNING ...`
  inside a transaction. There is never a SELECT-then-UPDATE. `CHECK (stock >= 0)` is a second safety net.
- **Atomic orders.** All input validation (empty items, qty <= 0, duplicate/unknown/inactive SKUs) happens first and
  returns 400. Then one transaction decrements every item; the first shortfall returns 409 and the rollback undoes
  anything already decremented.
- **No deadlocks between concurrent multi-item orders:** items are processed in SKU order, so all transactions take
  row locks in the same order.
- **Prices are server-owned.** `unit_price` is read from `products` in the same UPDATE; the client never sends prices
  and `total` is computed on the server.
- **Orders and history.** Every order writes `out` movements and every cancel writes `in` movements, so stock
  history is complete. A product that was ever moved or sold can never be deleted (`PRODUCT_HAS_HISTORY`);
  the FK is a backstop for the race where a movement appears right after the check.
- **Cancel is serialised** with `SELECT ... FOR UPDATE` on the order row: concurrent cancels cannot both restore stock.
- **`last_movement_at` is derived**, not stored: `max(created_at)` over `stock_movements`, backed by an index on
  `(product_id, created_at DESC)`. There is no denormalised column that could drift out of sync.
- **Money is integer IDR.** Stock value is summed as `bigint` in SQL to avoid overflow.
- **Inactive products cannot be ordered** (400), but their stock can still be adjusted.
- **Order ids can skip numbers** (e.g. after a rejected order). PostgreSQL sequences are not rolled back with
  the transaction; this is expected and harmless.
- **Frontend:** one `api.ts` module owns every URL, `fetch` call and error-envelope parse (network failures and 5xx
  responses are normalised to friendly messages). Shared types live in `types.ts`; TypeScript is strict with no `any`
  on domain data. After any mutation the app refetches products, summary and orders. The 409 `INSUFFICIENT_STOCK`
  from the database is shown in the adjust-stock modal and highlights the exact failing SKU row in the order form.

## What I would improve

- `Idempotency-Key` on `POST /api/orders`, the daily-sales report, and Dockerfiles so `docker compose up` runs
  all three services.
- Product create / edit / delete screens in the UI (the API already supports them).
- Component and end-to-end tests (React Testing Library, Playwright) for the 409 flows; run the backend tests with `-race`
  and in CI.
- Keep pagination, search and filter state in the URL; use `BIGINT` for `sales_orders.total`; structured logging with
  request ids; a request timeout and graceful shutdown in the Go server.

## Hours spent

Total: ~12 hours.
