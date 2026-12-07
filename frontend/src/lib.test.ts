import { describe, expect, it } from "vitest";
import { formatIDR, timeAgo, validateOrderDraft, validateQty } from "./lib";

describe("validateQty", () => {
  it("accepts positive integers", () => expect(validateQty("5")).toBeNull());
  it.each(["0", "-1", "1.5", "", "abc"])("rejects %j", (v) => expect(validateQty(v)).not.toBeNull());
});
describe("formatIDR", () => {
  it("uses dot thousands separators", () => expect(formatIDR(1234567)).toBe("Rp 1.234.567"));
});
describe("timeAgo", () => {
  const now = Date.parse("2026-01-01T12:00:00Z");
  it("handles null", () => expect(timeAgo(null, now)).toBe("—"));
  it("hours", () => expect(timeAgo("2026-01-01T10:00:00Z", now)).toBe("2h ago"));
  it("minutes", () => expect(timeAgo("2026-01-01T11:30:00Z", now)).toBe("30m ago"));
});
describe("validateOrderDraft", () => {
  it("flags empty customer, empty items", () => expect(validateOrderDraft("", [])).toHaveLength(2));
  it("flags duplicates and bad qty", () =>
    expect(validateOrderDraft("A", [{ sku: "X", qty: "1" }, { sku: "X", qty: "0" }])).toHaveLength(2));
  it("accepts valid draft", () => expect(validateOrderDraft("A", [{ sku: "X", qty: "2" }])).toEqual([]));
});
