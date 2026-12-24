export type Product = {agent_id:string;code:string;monthly_price_kopecks:number};
export type Marketplace = {currency:string;products:Product[];full_business?:{code:string;monthly_price_kopecks:number}};
export type Selection = {full:boolean; codes:string[]};

export function isMarketplace(value: unknown): value is Marketplace {
  if (!value || typeof value !== "object") return false;
  const plans = value as Marketplace;
  const priced = (item: Product | Marketplace["full_business"]) =>
    Boolean(item && typeof item.code === "string" && item.code.trim() &&
      Number.isSafeInteger(item.monthly_price_kopecks) && item.monthly_price_kopecks > 0);
  return plans.currency === "RUB" && Array.isArray(plans.products) && plans.products.length > 0 &&
    plans.products.every(p => priced(p) && typeof p.agent_id === "string" && p.agent_id.trim()) &&
    new Set(plans.products.map(p => p.code)).size === plans.products.length &&
    (plans.full_business === undefined || priced(plans.full_business));
}

const draftKey = "aba-subscription-selection-v1";

export function readSelection():Selection|null {
  try {
    const value = JSON.parse(localStorage.getItem(draftKey) ?? "null");
    if (typeof value?.full === "boolean" && Array.isArray(value.codes) && value.codes.length <= 7 &&
        value.codes.every((code:unknown) => typeof code === "string" && /^[A-Z_]{1,32}$/.test(code))) {
      return {full:value.full,codes:[...new Set<string>(value.codes)]};
    }
  } catch { /* Storage may be disabled in the browser. */ }
  return null;
}

export function saveSelection(selection:Selection) {
  try {
    if (selection.full || selection.codes.length) localStorage.setItem(draftKey, JSON.stringify(selection));
    else localStorage.removeItem(draftKey);
  } catch { /* Storage may be disabled in the browser. */ }
}
