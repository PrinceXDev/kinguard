import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { findPhones, normalizePhone, parsePhone, samePhone } from "./phone";

const e164s = (text: string) => findPhones(text).map((f) => f.e164);
const texts = (text: string) => findPhones(text).map((f) => f.text);

describe("findPhones: North America (unchanged behaviour)", () => {
  for (const [input, want] of [
    ["555 013 7788", "+15550137788"],
    ["(555) 013-7788", "+15550137788"],
    ["555.013.7788", "+15550137788"],
    ["5550137788", "+15550137788"],
    ["1 555 013 7788", "+15550137788"],
    ["+1 555 021 6666", "+15550216666"],
    ["+1 (555) 013-7788", "+15550137788"],
    ["1-800-633-4227", "+18006334227"],
    ["800.633.4227", "+18006334227"],
    ["+1 555 0137788", "+15550137788"],
  ]) {
    it(`reads ${input}`, () => assert.deepEqual(e164s(input), [want]));
  }
});

describe("findPhones: UK", () => {
  for (const [input, want] of [
    ["+44 7911 123456", "+447911123456"],
    ["+447911123456", "+447911123456"],
    ["+44 (0)20 7946 0958", "+442079460958"],
    ["0044 20 7946 0958", "+442079460958"],
    ["020 7946 0958", "+442079460958"],
    ["07911 123456", "+447911123456"],
    ["07911123456", "+447911123456"],
  ]) {
    it(`reads ${input}`, () => assert.deepEqual(e164s(input), [want]));
  }
});

describe("findPhones: India", () => {
  for (const [input, want] of [
    ["+91 98765 43210", "+919876543210"],
    ["+919876543210", "+919876543210"],
    ["0091 98765 43210", "+919876543210"],
    ["098765 43210", "+919876543210"],
    ["98765 43210", "+919876543210"],
    ["9876543210", "+919876543210"],
    ["+91 22 2765 4321", "+912227654321"],
  ]) {
    it(`reads ${input}`, () => assert.deepEqual(e164s(input), [want]));
  }
  it("does not read a bare Indian mobile as a US number", () => {
    assert.equal(parsePhone("98765 43210")?.countryCallingCode, "91");
  });
});

describe("findPhones: digits written in other scripts", () => {
  it("reads fullwidth digits", () => assert.deepEqual(e164s("０２０ ７９４６ ０９５８"), ["+442079460958"]));
  it("reads Arabic-Indic digits", () => assert.deepEqual(e164s("+91 ٩٨٧٦٥ ٤٣٢١٠"), ["+919876543210"]));
  it("reads Devanagari digits", () => assert.deepEqual(e164s("९८७६५४३२१०"), ["+919876543210"]));
  it("reads mixed ASCII and Devanagari", () => assert.deepEqual(e164s("+91 ९८७६५ 43210"), ["+919876543210"]));
});

describe("findPhones: things that are not phone numbers", () => {
  for (const input of [
    "4111 1111 1111 1111", // card number
    "4111111111111111",
    "123-45-6789", // SSN
    "192.168.100.200", // IPv4
    "192.168.1.100",
    "2026-11-29", // date
    "12345678", // short id
    "$1,500.00",
    "12:30 15:45 20:00",
    "555-0137", // 7-digit local number
    "1234567890", // US numbers cannot start with 1
    "0123456789",
    "1111111111",
    "+4420794609581234", // too long
    "+0 000 000 0000",
    "+999 123 456 789", // no such country code
    "00000000000",
    "abc5550137788", // glued to letters
    "5550137788abc",
    "order5550137788",
    "",
    "no digits here",
  ]) {
    it(`ignores ${JSON.stringify(input)}`, () => assert.deepEqual(findPhones(input), []));
  }
  it("ignores a number split over two lines", () => assert.deepEqual(findPhones("555 013\n7788"), []));
});

describe("findPhones: positions and context", () => {
  it("returns exact start and end", () => {
    const text = "Call 555 013 7788 now";
    const [f] = findPhones(text);
    assert.equal(text.slice(f.start, f.end), "555 013 7788");
  });
  it("excludes trailing punctuation", () => {
    assert.deepEqual(texts("call 555 013 7788."), ["555 013 7788"]);
    assert.deepEqual(texts("(call 555 013 7788)"), ["555 013 7788"]);
    assert.deepEqual(texts("555 013 7788, thanks"), ["555 013 7788"]);
  });
  it("finds several numbers of different countries in order", () => {
    const text = "Call (555) 013-7788 or 020 7946 0958, then +91 98765 43210!";
    assert.deepEqual(e164s(text), ["+15550137788", "+442079460958", "+919876543210"]);
    for (const f of findPhones(text)) assert.equal(text.slice(f.start, f.end), f.text);
  });
  it("splits two numbers separated only by a space", () => {
    const text = "555 013 7788 555 021 6666";
    assert.deepEqual(e164s(text), ["+15550137788", "+15550216666"]);
    for (const f of findPhones(text)) assert.equal(text.slice(f.start, f.end), f.text);
  });
  it("splits a US and a UK number separated only by a space", () => {
    assert.deepEqual(e164s("555 013 7788 +44 7911 123456"), ["+15550137788", "+447911123456"]);
  });
  it("drops an extension but keeps the number", () => {
    assert.deepEqual(e164s("+91 98765 43210 x123"), ["+919876543210"]);
    assert.deepEqual(e164s("+1 800 555 1234 ext 5"), ["+18005551234"]);
  });
  it("finds a number inside a sentence with other digits", () => {
    assert.deepEqual(e164s("On 2026-11-29 at 10:30 call 020 7946 0958 about order 12345678"), ["+442079460958"]);
  });
  it("gives the same answer when called repeatedly", () => {
    assert.deepEqual(e164s("555 013 7788"), ["+15550137788"]);
    assert.deepEqual(e164s("555 013 7788"), ["+15550137788"]);
  });
  it("copes with very long digit strings without hanging", () => {
    const start = Date.now();
    findPhones("1 ".repeat(5000));
    findPhones("5".repeat(20000));
    assert.ok(Date.now() - start < 2000);
  });
});

describe("normalizePhone and samePhone", () => {
  it("treats formatting as irrelevant", () => {
    assert.ok(samePhone("(555) 010-2000", "+1 555 010 2000"));
    assert.ok(samePhone("555.010.2000", "+15550102000"));
    assert.ok(samePhone("1-800-633-4227", "(800) 633 4227"));
  });
  it("matches UK and Indian national and international forms", () => {
    assert.ok(samePhone("020 7946 0958", "+44 20 7946 0958"));
    assert.ok(samePhone("0044 20 7946 0958", "+44 (0)20 7946 0958"));
    assert.ok(samePhone("98765 43210", "+91 98765 43210"));
    assert.ok(samePhone("098765 43210", "+919876543210"));
  });
  it("accepts a tel: prefix", () => assert.ok(samePhone("tel:+15550102000", "+1 555 010 2000")));
  it("does not match different numbers", () => {
    assert.ok(!samePhone("555 010 2000", "555 010 3000"));
    assert.ok(!samePhone("+44 7911 123456", "+44 7911 123457"));
  });
  it("does not match the same digits in different countries", () => {
    assert.ok(!samePhone("+44 7911 123456", "+91 7911 123456"));
    assert.ok(!samePhone("+1 555 010 2000", "+44 555 010 2000"));
  });
  it("is never true for empty or non-phone input", () => {
    assert.ok(!samePhone("", ""));
    assert.ok(!samePhone("abc", "abc"));
    assert.ok(!samePhone("asha@kinfamily.example", "asha@kinfamily.example"));
    assert.equal(normalizePhone("   "), undefined);
  });
  it("does not accept a number hidden inside other text", () => {
    assert.ok(!samePhone("Asha <+1 555 010 2000>", "+1 555 010 2000"));
    assert.ok(!samePhone("Not Asha +1 555 010 2000", "+1 555 010 2000"));
    assert.ok(!samePhone("+1 555 010 2000 and 555 010 3000", "+1 555 010 2000"));
  });
});
