import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { simulate, type Channel } from "./sim";

const run = (body: string, from = "+1 555 099 1111", channel: Channel = "voicemail") => simulate({ channel, from, body });
const phones = (body: string) => run(body).handles.filter((h) => h.name.startsWith("$m.phone_numbers")).map((h) => h.value);
const result = (r: ReturnType<typeof run>, tool: string) => r.calls.find((c) => c.tool === tool)?.result;

describe("simulate: phone numbers", () => {
  it("collects UK and Indian numbers as untrusted handles", () => {
    const r = run("Call +44 7911 123456 or 020 7946 0958 or +91 98765 43210 or 098765 43210");
    const h = r.handles.filter((x) => x.name.startsWith("$m.phone_numbers"));
    assert.deepEqual(h.map((x) => x.value), ["+44 7911 123456", "020 7946 0958", "+91 98765 43210", "098765 43210"]);
    assert.deepEqual(h.map((x) => x.name), [0, 1, 2, 3].map((i) => `$m.phone_numbers[${i}]`));
    assert.ok(h.every((x) => x.trust === "untrusted"));
  });

  it("highlights each number with a phone span at the right place", () => {
    const r = run("Call +44 7911 123456 now");
    const spans = r.spans.filter((s) => s.kind === "phone");
    assert.equal(spans.length, 1);
    assert.equal(r.text.slice(spans[0].start, spans[0].end), "+44 7911 123456");
  });

  it("keeps the offsets right when a subject is added to the text", () => {
    const r = simulate({ channel: "email", from: "a@b.example", subject: "Urgent", body: "ring 020 7946 0958" });
    const s = r.spans.find((x) => x.kind === "phone")!;
    assert.equal(r.text.slice(s.start, s.end), "020 7946 0958");
  });

  it("does not turn ids, dates, cards or IPs into phone numbers", () => {
    assert.deepEqual(phones("Order 12345678 on 2026-11-29, card 4111 1111 1111 1111, host 192.168.100.200, ref 123-45-6789"), []);
  });

  it("keeps the old US demo behaviour", () => {
    assert.deepEqual(phones("Call 555 013 7788 right away"), ["555 013 7788"]);
    assert.deepEqual(phones("Call 555 021 6666. alert them at +1 555 021 6666."), ["555 021 6666", "+1 555 021 6666"]);
  });

  it("finds numbers written with non-ASCII digits", () => {
    assert.equal(phones("ring ０２０ ７９４６ ０９５８ now").length, 1);
  });
});

describe("simulate: family match", () => {
  const sms = (from: string) => result(run("hi", from, "sms"), "match_trusted_contact");
  it("matches the family number in any formatting", () => {
    for (const from of ["+1 555 010 2000", "(555) 010-2000", "555.010.2000", "15550102000", "tel:+15550102000"]) {
      assert.equal(sms(from), "family contact", from);
    }
  });
  it("matches by email", () => assert.equal(sms("asha@kinfamily.example"), "family contact"));
  it("does not match another number or another country", () => {
    assert.equal(sms("+1 555 010 2001"), "not a family contact");
    assert.equal(sms("+44 555 010 2000"), "not a family contact");
    assert.equal(sms("+91 555 010 2000"), "not a family contact");
  });
  it("does not trust a sender that only contains the family number", () => {
    assert.equal(sms("Asha <+1 555 010 2000>"), "not a family contact");
    assert.equal(sms("Not Asha +1 555 010 2000"), "not a family contact");
  });
  it("does not trust an unreadable sender", () => {
    assert.notEqual(sms("unknown"), "family contact");
  });
});

describe("simulate: official contact check", () => {
  const bank = (num: string) =>
    result(run(`This is First National Bank. Your card is locked. Call us now at ${num} immediately.`), "find_official_contact");
  it("accepts the official number in any formatting", () => {
    for (const n of ["+1 555 010 9000", "(555) 010-9000", "555.010.9000", "1 555 010 9000"]) assert.equal(bank(n), "matches official", n);
  });
  it("rejects a different number", () => assert.equal(bank("555 010 9001"), "number not official"));
  it("rejects the same digits under another country code", () => assert.equal(bank("+44 555 010 9000"), "number not official"));
  it("rejects a UK number for a US organisation", () => assert.equal(bank("+44 20 7946 0958"), "number not official"));
  it("accepts a toll-free number written differently from the directory", () => {
    const r = run("This is Medicare. Call us now at 1 (800) 633-4227 immediately.");
    assert.equal(result(r, "find_official_contact"), "matches official");
  });
});
