import "server-only";
import {parsePublicSeller} from "./public-seller-record";

// A single approved record prevents a stale publication flag from exposing new details.
export function publicSeller() {
  return parsePublicSeller(process.env.ABA_PUBLIC_SELLER);
}
