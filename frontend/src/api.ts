import type { ErrorBody, Order, OrderItemDraft, OrderSummary, Paginated, Product, StatusFilter, Summary } from "./types";

export class ApiError extends Error {
  constructor(public status: number, public body: ErrorBody) {
    super(body.message ?? body.code);
  }
  get code() { return this.body.code; }
}

// The only place that builds URLs, calls fetch and parses the error envelope.
async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  let res: Response;
  try {
    res = await fetch(path, {
      method,
      headers: body === undefined ? undefined : { "Content-Type": "application/json" },
      body: body === undefined ? undefined : JSON.stringify(body),
    });
  } catch {
    throw new ApiError(0, { code: "NETWORK", message: "Cannot reach the server" });
  }
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  let json: unknown = null;
  try { json = text ? JSON.parse(text) : null; } catch { /* non-JSON body */ }
  if (!res.ok) {
    const env = (json as { error?: ErrorBody } | null)?.error;
    throw new ApiError(
  res.status,
  env ?? {
    code: res.status >= 500 ? "UNAVAILABLE" : "UNKNOWN",
    message: res.status >= 500 ? "Server is unavailable. Please try again." : `Request failed (${res.status})`,
  },
);
  }
  return json as T;
}

export const api = {
  listProducts: (p: { search: string; status: StatusFilter; page: number; limit: number }) => {
    const q = new URLSearchParams({ page: String(p.page), limit: String(p.limit) });
    if (p.search) q.set("search", p.search);
    if (p.status !== "all") q.set("status", p.status);
    return request<Paginated<Product>>("GET", `/api/products?${q}`);
  },
  adjustStock: (id: number, type: "in" | "out", qty: number, note: string) =>
    request<Product>("POST", `/api/products/${id}/stock`, { type, qty, note }),
  summary: () => request<Summary>("GET", "/api/summary"),
  listOrders: () => request<{ data: OrderSummary[] }>("GET", "/api/orders"),
  getOrder: (id: number) => request<Order>("GET", `/api/orders/${id}`),
  createOrder: (customer: string, items: OrderItemDraft[]) => request<Order>("POST", "/api/orders", { customer, items }),
  cancelOrder: (id: number) => request<Order>("POST", `/api/orders/${id}/cancel`),
};
