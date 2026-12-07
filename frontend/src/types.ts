// Single source of truth for API shapes.
export interface Product {
  id: number; sku: string; name: string; price: number; stock: number;
  is_active: boolean; created_at: string; last_movement_at: string | null;
}
export interface Paginated<T> { data: T[]; page: number; limit: number; total: number }
export interface OrderItem { sku: string; qty: number; unit_price: number }
export type OrderStatus = "CREATED" | "CANCELLED";
export interface Order {
  id: number; customer: string; status: OrderStatus; total: number;
  created_at: string; cancelled_at: string | null; items: OrderItem[];
}
export type OrderSummary = Omit<Order, "items">;
export interface Summary { total_products: number; active_products: number; stock_value: number; low_stock: number }
export interface ErrorBody { code: string; message?: string; available?: number; sku?: string; messages?: string[] }
export type StatusFilter = "all" | "active" | "inactive" | "low";
export interface OrderItemDraft { sku: string; qty: number }
