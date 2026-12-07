import { useEffect, useState } from "react";
import { api, ApiError } from "./api";
import { LOW_STOCK, formatIDR, timeAgo, toItems, validateOrderDraft, validateQty } from "./lib";
import type { Order, OrderSummary, Paginated, Product, StatusFilter, Summary } from "./types";

function useDebounce<T>(value: T, ms = 300): T {
  const [v, setV] = useState(value);
  useEffect(() => { const t = setTimeout(() => setV(value), ms); return () => clearTimeout(t); }, [value, ms]);
  return v;
}
const errText = (e: unknown): string => (e instanceof ApiError ? e.message : "Unexpected error");

// ---------- summary cards ----------
function SummaryCards({ refreshKey }: { refreshKey: number }) {
  const [s, setS] = useState<Summary | null>(null);
  useEffect(() => { api.summary().then(setS).catch(() => setS(null)); }, [refreshKey]);
  const items: [string, string][] = s
    ? [["Total products", String(s.total_products)], ["Active products", String(s.active_products)],
       ["Stock value", formatIDR(s.stock_value)], [`Low stock (≤ ${LOW_STOCK})`, String(s.low_stock)]]
    : [["Total products", "…"], ["Active products", "…"], ["Stock value", "…"], ["Low stock", "…"]];
  return <div className="cards">{items.map(([l, v]) => <div className="card" key={l}><b>{v}</b><span>{l}</span></div>)}</div>;
}

// ---------- adjust stock modal ----------
function AdjustModal({ product, onClose, onDone }: { product: Product; onClose: () => void; onDone: () => void }) {
  const [type, setType] = useState<"in" | "out">("in");
  const [qty, setQty] = useState("");
  const [note, setNote] = useState("");
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const qtyErr = qty === "" ? null : validateQty(qty);

  async function submit() {
    const v = validateQty(qty);
    if (v) { setError(v); return; }
    setSaving(true); setError(null);
    try {
      await api.adjustStock(product.id, type, Number(qty), note);
      onDone(); onClose();
    } catch (e) {
      if (e instanceof ApiError && e.code === "INSUFFICIENT_STOCK")
        setError(`Insufficient stock: only ${e.body.available ?? 0} available`);
      else setError(errText(e));
      setSaving(false);
    }
  }
  return (
    <div className="overlay"><div className="modal">
      <h2>Adjust stock — {product.sku}</h2>
      <p>Current stock: <b>{product.stock}</b></p>
      <label>Direction</label>
      <select value={type} onChange={(e) => setType(e.target.value as "in" | "out")}>
        <option value="in">Stock in</option><option value="out">Stock out</option>
      </select>
      <label>Quantity</label>
      <input value={qty} onChange={(e) => setQty(e.target.value)} inputMode="numeric" />
      {qtyErr && <div className="err">{qtyErr}</div>}
      <label>Note</label>
      <input value={note} onChange={(e) => setNote(e.target.value)} />
      {error && <div className="err" role="alert">{error}</div>}
      <p><button className="primary" disabled={saving || validateQty(qty) !== null} onClick={submit}>{saving ? "Saving…" : "Save"}</button>{" "}
        <button onClick={onClose} disabled={saving}>Cancel</button></p>
    </div></div>
  );
}

// ---------- products page ----------
type ListState = { status: "loading" | "error" | "ok"; data?: Paginated<Product>; error?: string };
const FILTERS: [StatusFilter, string][] = [["all", "All"], ["active", "Active"], ["inactive", "Inactive"], ["low", "Low stock"]];

function ProductsPage({ refreshKey, onChanged }: { refreshKey: number; onChanged: () => void }) {
  const [search, setSearch] = useState("");
  const q = useDebounce(search, 300);
  const [filter, setFilter] = useState<StatusFilter>("all");
  const [page, setPage] = useState(1);
  const [state, setState] = useState<ListState>({ status: "loading" });
  const [reload, setReload] = useState(0);
  const [adjusting, setAdjusting] = useState<Product | null>(null);
  const limit = 10;

  useEffect(() => {
    let cancelled = false;
    setState((s) => ({ ...s, status: "loading" }));
    api.listProducts({ search: q, status: filter, page, limit })
      .then((data) => { if (!cancelled) setState({ status: "ok", data }); })
      .catch((e) => { if (!cancelled) setState({ status: "error", error: errText(e) }); });
    return () => { cancelled = true; };
  }, [q, filter, page, refreshKey, reload]);

  const d = state.data;
  const pages = d ? Math.max(1, Math.ceil(d.total / limit)) : 1;
  return (
    <div>
      <p>
        <input placeholder="Search SKU or name…" value={search} onChange={(e) => { setSearch(e.target.value); setPage(1); }} />{" "}
        <span className="filters">{FILTERS.map(([k, l]) =>
          <button key={k} className={filter === k ? "on" : ""} onClick={() => { setFilter(k); setPage(1); }}>{l}</button>)}</span>
      </p>
      {state.status === "error" && <div className="err">{state.error} <button onClick={() => setReload((n) => n + 1)}>Retry</button></div>}
      <table>
        <thead><tr><th>SKU</th><th>Name</th><th className="num">Price</th><th className="num">Stock</th><th>Status</th><th>Last movement</th><th /></tr></thead>
        <tbody>
          {state.status === "loading" && !d && Array.from({ length: 5 }, (_, i) =>
            <tr className="skeleton" key={i}>{Array.from({ length: 7 }, (_, j) => <td key={j}><div /></td>)}</tr>)}
          {d?.data.map((p) => (
            <tr key={p.id} style={{ opacity: state.status === "loading" ? 0.5 : 1 }}>
              <td>{p.sku}</td><td>{p.name}</td><td className="num">{formatIDR(p.price)}</td>
              <td className="num">{p.stock} {p.stock <= LOW_STOCK && <span className="badge low">low</span>}</td>
              <td><span className={`badge ${p.is_active ? "ok" : "off"}`}>{p.is_active ? "Active" : "Inactive"}</span></td>
              <td>{timeAgo(p.last_movement_at)}</td>
              <td><button onClick={() => setAdjusting(p)}>Adjust stock</button></td>
            </tr>))}
        </tbody>
      </table>
      {state.status === "ok" && d?.data.length === 0 && <div className="empty">No products found.</div>}
      {d && <p>Page {page} / {pages} ({d.total} products){" "}
        <button disabled={page <= 1} onClick={() => setPage(page - 1)}>Prev</button>{" "}
        <button disabled={page >= pages} onClick={() => setPage(page + 1)}>Next</button></p>}
      {adjusting && <AdjustModal product={adjusting} onClose={() => setAdjusting(null)} onDone={onChanged} />}
    </div>
  );
}

// ---------- create order ----------
interface Row { sku: string; qty: string }

function NewOrder({ refreshKey, onCreated }: { refreshKey: number; onCreated: (o: Order) => void }) {
  const [customer, setCustomer] = useState("");
  const [rows, setRows] = useState<Row[]>([{ sku: "", qty: "1" }]);
  const [skus, setSkus] = useState<string[]>([]);
  const [msgs, setMsgs] = useState<string[]>([]);
  const [failed, setFailed] = useState<{ sku: string; available: number } | null>(null);
  const [created, setCreated] = useState<Order | null>(null);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    api.listProducts({ search: "", status: "active", page: 1, limit: 100 }).then((r) => setSkus(r.data.map((p) => p.sku))).catch(() => setSkus([]));
  }, [refreshKey]);

  const setRow = (i: number, patch: Partial<Row>) => setRows(rows.map((r, j) => (j === i ? { ...r, ...patch } : r)));

  async function submit() {
    setMsgs([]); setFailed(null); setCreated(null);
    const problems = validateOrderDraft(customer, rows);
    if (problems.length) { setMsgs(problems); return; }
    setSaving(true);
    try {
      const o = await api.createOrder(customer.trim(), toItems(rows));
      setCreated(o); onCreated(o);
      setCustomer(""); setRows([{ sku: "", qty: "1" }]);
    } catch (e) {
      if (e instanceof ApiError && e.code === "INSUFFICIENT_STOCK" && e.body.sku !== undefined)
        setFailed({ sku: e.body.sku, available: e.body.available ?? 0 });
      else if (e instanceof ApiError && e.body.messages) setMsgs(e.body.messages);
      else setMsgs([errText(e)]);
    } finally { setSaving(false); }
  }

  return (
    <div className="panel">
      <h2>New order</h2>
      <input placeholder="Customer name" value={customer} onChange={(e) => setCustomer(e.target.value)} />
      <datalist id="skus">{skus.map((s) => <option key={s} value={s} />)}</datalist>
      {rows.map((r, i) => (
        <div key={i} className={`row ${failed && failed.sku === r.sku.trim() ? "bad" : ""}`}>
          <input list="skus" placeholder="SKU" value={r.sku} onChange={(e) => setRow(i, { sku: e.target.value })} />
          <input placeholder="Qty" value={r.qty} onChange={(e) => setRow(i, { qty: e.target.value })} style={{ width: 70 }} />
          <button onClick={() => setRows(rows.filter((_, j) => j !== i))} disabled={rows.length === 1}>✕</button>
        </div>))}
      <button onClick={() => setRows([...rows, { sku: "", qty: "1" }])}>+ Add item</button>{" "}
      <button className="primary" disabled={saving} onClick={submit}>{saving ? "Creating…" : "Create order"}</button>
      {failed && <div className="err" role="alert">Insufficient stock for <b>{failed.sku}</b>: only {failed.available} available. Nothing was changed.</div>}
      {msgs.length > 0 && <div className="err" role="alert"><ul>{msgs.map((m) => <li key={m}>{m}</li>)}</ul></div>}
      {created && <div className="okmsg">Order #{created.id} created for {created.customer}. Total: <b>{formatIDR(created.total)}</b></div>}
    </div>
  );
}

// ---------- order detail ----------
function OrderDetail({ id, refreshKey, onChanged }: { id: number; refreshKey: number; onChanged: () => void }) {
  const [order, setOrder] = useState<Order | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [confirming, setConfirming] = useState(false);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    setError(null);
    api.getOrder(id).then(setOrder).catch((e) => setError(errText(e)));
  }, [id, refreshKey]);

  async function cancel() {
    setBusy(true); setError(null);
    try { setOrder(await api.cancelOrder(id)); onChanged(); }
    catch (e) { setError(errText(e)); }
    finally { setBusy(false); setConfirming(false); }
  }
  if (error && !order) return <div className="err">{error}</div>;
  if (!order) return <div className="panel">Loading…</div>;
  return (
    <div className="panel">
      <h2>Order #{order.id} — {order.customer} <span className={`badge ${order.status === "CREATED" ? "ok" : "bad"}`}>{order.status}</span></h2>
      <table><thead><tr><th>SKU</th><th className="num">Qty</th><th className="num">Unit price</th><th className="num">Subtotal</th></tr></thead>
        <tbody>{order.items.map((it) => <tr key={it.sku}><td>{it.sku}</td><td className="num">{it.qty}</td>
          <td className="num">{formatIDR(it.unit_price)}</td><td className="num">{formatIDR(it.qty * it.unit_price)}</td></tr>)}</tbody></table>
      <p><b>Total: {formatIDR(order.total)}</b></p>
      {error && <div className="err">{error}</div>}
      {order.status === "CREATED" && (confirming
        ? <p>Cancel this order and restore stock? <button className="danger" disabled={busy} onClick={cancel}>Yes, cancel order</button>{" "}
            <button onClick={() => setConfirming(false)} disabled={busy}>Keep</button></p>
        : <button className="danger" onClick={() => setConfirming(true)}>Cancel order</button>)}
    </div>
  );
}

function OrdersPage({ refreshKey, onChanged }: { refreshKey: number; onChanged: () => void }) {
  const [list, setList] = useState<OrderSummary[]>([]);
  const [selected, setSelected] = useState<number | null>(null);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => { api.listOrders().then((r) => { setList(r.data); setError(null); }).catch((e) => setError(errText(e))); }, [refreshKey]);
  return (
    <div>
      <NewOrder refreshKey={refreshKey} onCreated={(o) => { setSelected(o.id); onChanged(); }} />
      <h2>Orders</h2>
      {error && <div className="err">{error}</div>}
      <table><thead><tr><th>#</th><th>Customer</th><th>Status</th><th className="num">Total</th><th>Created</th><th /></tr></thead>
        <tbody>{list.map((o) => <tr key={o.id}><td>{o.id}</td><td>{o.customer}</td>
          <td><span className={`badge ${o.status === "CREATED" ? "ok" : "bad"}`}>{o.status}</span></td>
          <td className="num">{formatIDR(o.total)}</td><td>{timeAgo(o.created_at)}</td>
          <td><button onClick={() => setSelected(o.id)}>Details</button></td></tr>)}</tbody></table>
      {selected !== null && <OrderDetail id={selected} refreshKey={refreshKey} onChanged={onChanged} />}
    </div>
  );
}

export default function App() {
  const [tab, setTab] = useState<"products" | "orders">("products");
  const [refreshKey, setRefreshKey] = useState(0);
  const bump = () => setRefreshKey((n) => n + 1); // refetch summary, products and orders after any mutation
  return (
    <main>
      <h1>StockFlow</h1>
      <SummaryCards refreshKey={refreshKey} />
      <p className="tabs">
        <button className={tab === "products" ? "on" : ""} onClick={() => setTab("products")}>Products</button>
        <button className={tab === "orders" ? "on" : ""} onClick={() => setTab("orders")}>Orders</button>
      </p>
      {tab === "products" ? <ProductsPage refreshKey={refreshKey} onChanged={bump} /> : <OrdersPage refreshKey={refreshKey} onChanged={bump} />}
    </main>
  );
}
