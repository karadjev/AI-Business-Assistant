import "server-only";
import {readFileSync} from "node:fs";
import {parsePublicSeller} from "./public-seller-record";

// Prefer the web-only Docker secret. Keep the environment fallback for local
// isolated review tests; never accept an arbitrary path from the environment.
export function publicSeller() {
  if (process.env.ABA_PUBLIC_SELLER_FILE) {
    if (process.env.ABA_PUBLIC_SELLER_FILE !== "/run/secrets/public_seller") return null;
    try { return parsePublicSeller(readFileSync("/run/secrets/public_seller", "utf8")); }
    catch { return null; }
  }
  return parsePublicSeller(process.env.ABA_PUBLIC_SELLER);
}
