const statuses = {
  ip: "Индивидуальный предприниматель",
  self_employed: "Самозанятый",
} as const;

function validInn(value: string) {
  if (!/^\d{12}$/.test(value)) return false;
  const digits = [...value].map(Number);
  return [[7,2,4,10,3,5,9,4,6,8],[3,7,2,4,10,3,5,9,4,6,8]].every(weights =>
    weights.reduce((sum, weight, index) => sum + weight * digits[index], 0) % 11 % 10 === digits[weights.length]);
}

// Only the explicitly approved public fields are returned. The original record never reaches the client.
export function parsePublicSeller(raw: string | undefined) {
  if (!raw || raw.length > 2048) return null;
  try {
    const {ownerApproved, fullName, inn, status, email, phone} = JSON.parse(raw);
    if (ownerApproved !== true || typeof fullName !== "string" ||
        fullName.length > 180 || !/^\p{L}[\p{L}\p{M} .’'-]*$/u.test(fullName) ||
        fullName.trim().split(/ +/).length < 2 ||
        typeof inn !== "string" || !validInn(inn) ||
        typeof status !== "string" || !Object.hasOwn(statuses, status) ||
        typeof email !== "string" || email.length > 254 || !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email) ||
        (phone !== undefined && (typeof phone !== "string" || !/^\+[1-9]\d{7,14}$/.test(phone)))) {
      return null;
    }
    return {fullName: fullName.trim(), inn, status: statuses[status as keyof typeof statuses], email, phone: phone as string | undefined};
  } catch {
    return null;
  }
}
