import {apiBaseURL} from "./config";
import {isMarketplace, type Marketplace} from "./subscriptions";

export async function publicPlans(): Promise<Marketplace | null> {
  try {
    const response = await fetch(`${apiBaseURL()}/api/v1/subscription-plans`, {
      cache: "no-store", redirect: "error", signal: AbortSignal.timeout(4000),
    });
    if (!response.ok) return null;
    const plans: unknown = await response.json();
    return isMarketplace(plans) ? plans : null;
  } catch {
    return null;
  }
}
