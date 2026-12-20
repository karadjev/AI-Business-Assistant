export type Product = {agent_id:string;code:string;monthly_price_kopecks:number};
export type Marketplace = {currency:string;products:Product[];full_business?:{code:string;monthly_price_kopecks:number}};
export type Selection = {full:boolean; codes:string[]};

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
