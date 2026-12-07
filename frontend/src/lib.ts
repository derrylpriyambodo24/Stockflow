import type { OrderItemDraft } from "./types";

export const LOW_STOCK = 10;

export const formatIDR = (n: number): string => "Rp " + new Intl.NumberFormat("id-ID").format(n);

export function timeAgo(iso: string | null, now: number = Date.now()): string {
  if (!iso) return "—";
  const s = Math.max(0, Math.floor((now - new Date(iso).getTime()) / 1000));
  if (s < 60) return "just now";
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m ago`;
  const h = Math.floor(m / 60);
  if (h < 24) return `${h}h ago`;
  return `${Math.floor(h / 24)}d ago`;
}

/** Returns an error message, or null when valid (integer > 0). */
export function validateQty(v: string): string | null {
  if (!/^\d+$/.test(v.trim()) || Number(v) <= 0) return "Quantity must be a whole number greater than 0";
  return null;
}

export function validateOrderDraft(customer: string, rows: { sku: string; qty: string }[]): string[] {
  const m: string[] = [];
  if (!customer.trim()) m.push("Customer is required");
  if (rows.length === 0) m.push("Add at least one item");
  const seen = new Set<string>();
  rows.forEach((r, i) => {
    const sku = r.sku.trim();
    if (!sku) m.push(`Row ${i + 1}: SKU is required`);
    else if (seen.has(sku)) m.push(`Duplicate SKU: ${sku}`);
    seen.add(sku);
    const q = validateQty(r.qty);
    if (q) m.push(`Row ${i + 1}: ${q}`);
  });
  return m;
}

export const toItems = (rows: { sku: string; qty: string }[]): OrderItemDraft[] =>
  rows.map((r) => ({ sku: r.sku.trim(), qty: Number(r.qty) }));
