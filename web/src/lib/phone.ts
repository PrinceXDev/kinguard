import { parsePhoneNumberFromString, type PhoneNumber } from "libphonenumber-js/min";

export interface FoundPhone { start: number; end: number; text: string; e164: string }

// Loose candidate: digits (any script) joined by spaces, dots, dashes or brackets, not glued to
// letters or other digits. Newlines are excluded so two lines are never merged into one number.
const SEP = String.raw`[\p{Nd}\t  ().\-]`;
const reCandidate = new RegExp(String.raw`(?<![\p{L}\p{N}_])\+?\(?\p{Nd}${SEP}{5,60}\p{Nd}(?![\p{L}\p{N}_])`, "gu");
const reIPv4 = /^\d{1,3}(?:\.\d{1,3}){3}$/;

// Maps digits from any script (fullwidth, Arabic-Indic, Devanagari...) to ASCII.
const asciiDigits = (s: string): string => {
  let out = "";
  for (const ch of s) {
    if (!/\p{Nd}/u.test(ch) || /[0-9]/.test(ch)) {
      out += ch;
      continue;
    }
    let cp = ch.codePointAt(0)!;
    let steps = 0;
    while (/\p{Nd}/u.test(String.fromCodePoint(cp - 1)) && steps < 9) {
      cp--;
      steps++;
    }
    out += String(steps % 10);
  }
  return out;
};

// "+"/"00" numbers are international. Bare numbers are read in the demo's home region (US),
// then UK and India. A bare number must have a real national length so ids, cards and IPs
// don't count, and a valid UK/India number wins over a merely well-shaped US one.
export const parsePhone = (input: string): PhoneNumber | undefined => {
  let t = asciiDigits(input).trim();
  if (reIPv4.test(t)) return undefined;
  if (/^00/.test(t)) t = "+" + t.slice(2);
  if (t.startsWith("+")) {
    const p = parsePhoneNumberFromString(t);
    return p?.isPossible() ? p : undefined;
  }
  const digitCount = t.replace(/\D/g, "").length;
  if (digitCount < 10 || digitCount > 11) return undefined;

  const national10 = (p: PhoneNumber | undefined) => (p?.nationalNumber.length === 10 ? p : undefined);
  const strip = t.replace(/[^\d]/g, "");

  // A leading 0 is the UK/India trunk prefix ("020 7946 0958", "098765 43210").
  if (strip.startsWith("0")) {
    for (const c of ["GB", "IN"] as const) {
      const p = parsePhoneNumberFromString(t, c);
      if (p?.isValid() && national10(p)) return p;
    }
    return undefined;
  }

  const us = parsePhoneNumberFromString(t, "US");
  if (us?.isValid() && national10(us)) return us;
  // Indian mobiles start 6-9; written bare ("98765 43210") they are not a valid US number.
  const inn = parsePhoneNumberFromString(t, "IN");
  if (inn?.isValid() && national10(inn) && /^[6-9]/.test(inn.nationalNumber)) return inn;
  // Fictional US numbers (the demo's 555 range) are well-formed but not "valid".
  if (us?.isPossible() && national10(us) && /^[2-9]/.test(us.nationalNumber)) return us;
  return undefined;
};

// A candidate that is not one number may be several run together ("555 013 7788 555 021 6666").
// Take the longest run of space-separated groups that parses, then continue after it.
const splitCandidate = (cand: string, base: number): FoundPhone[] => {
  const whole = parsePhone(cand);
  if (whole) return [{ start: base, end: base + cand.length, text: cand, e164: whole.number }];

  const groups = [...cand.matchAll(/\S+/g)].map((m) => ({ s: m.index!, e: m.index! + m[0].length }));
  const found: FoundPhone[] = [];
  let i = 0;
  while (i < groups.length) {
    let hit: FoundPhone | undefined;
    let next = i + 1;
    for (let j = groups.length - 1; j >= i && !hit; j--) {
      const text = cand.slice(groups[i].s, groups[j].e);
      const p = parsePhone(text);
      if (p) {
        hit = { start: base + groups[i].s, end: base + groups[j].e, text, e164: p.number };
        next = j + 1;
      }
    }
    if (hit) found.push(hit);
    i = next;
  }
  return found;
};

export const findPhones = (text: string): FoundPhone[] => {
  const out: FoundPhone[] = [];
  for (const m of text.matchAll(reCandidate)) out.push(...splitCandidate(m[0], m.index!));
  return out;
};

// Only a bare phone string (optionally "tel:"-prefixed) counts as a number here. A sender like
// "Asha <+1 555 010 2000>" is not treated as that number, because a match marks the sender trusted.
export const normalizePhone = (s: string): string | undefined => {
  const t = s.trim().replace(/^tel:/i, "");
  if (!/^[+\p{Nd}\t  ().\-]+$/u.test(t)) return undefined;
  return parsePhone(t)?.number;
};

export const samePhone = (a: string, b: string): boolean => {
  const na = normalizePhone(a);
  return na !== undefined && na === normalizePhone(b);
};
