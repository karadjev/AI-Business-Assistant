import "server-only";

const statuses = {
  ip: "Индивидуальный предприниматель",
  self_employed: "Самозанятый",
} as const;

// A single approved record prevents a stale publication flag from exposing new details.
export function publicSeller() {
  const raw = process.env.ABA_PUBLIC_SELLER;
  if (!raw || raw.length > 2048) return null;
  try {
    const {ownerApproved, fullName, inn, status, email} = JSON.parse(raw);
    if (ownerApproved !== true || typeof fullName !== "string" ||
        fullName.length > 180 || !/^\p{L}[\p{L}\p{M} .’'-]*$/u.test(fullName) ||
        fullName.trim().split(/ +/).length < 2 ||
        typeof inn !== "string" || !/^\d{12}$/.test(inn) ||
        typeof status !== "string" || !Object.hasOwn(statuses, status) ||
        typeof email !== "string" || email.length > 254 || !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email)) {
      return null;
    }
    return {fullName: fullName.trim(), inn, status: statuses[status as keyof typeof statuses], email};
  } catch {
    return null;
  }
}
