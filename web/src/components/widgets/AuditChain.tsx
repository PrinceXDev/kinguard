"use client";

import { animate, stagger } from "animejs";
import { useCallback, useEffect, useRef, useState } from "react";

// A real hash chain, built in the browser with WebCrypto, verified with the
// same three checks as internal/audit.Verify: prev link, content hash, ed25519.
type Entry = { seq: number; type: string; data: Record<string, unknown>; prev: string; hash: string; sig: string };
type Check = { ok: boolean; msg: string } | null;

const GENESIS = "0".repeat(64);
const BASE: Pick<Entry, "type" | "data">[] = [
  { type: "run.started", data: { channel: "voicemail", text_sha256: "9f2c…e1", text_len: 214 } },
  { type: "extract.span", data: { label: "phone", trust: "untrusted" } },
  { type: "policy.decision", data: { tool: "alert_family", allow: false, rule: "default-deny" } },
  { type: "tool.finished", data: { tool: "quarantine_message", ok: true } },
  { type: "verdict", data: { label: "scam", confidence: 0.99 } },
  { type: "run.finished", data: { status: "done" } },
];

const hex = (b: ArrayBuffer) => [...new Uint8Array(b)].map((x) => x.toString(16).padStart(2, "0")).join("");
const b64 = (b: ArrayBuffer) => btoa(String.fromCharCode(...new Uint8Array(b)));
const unb64 = (s: string) => Uint8Array.from(atob(s), (c) => c.charCodeAt(0));
const enc = new TextEncoder();
const digest = async (e: Entry) => {
  const body = JSON.stringify({ seq: e.seq, type: e.type, data: e.data, prev: e.prev, hash: "", sig: "" });
  return hex(await crypto.subtle.digest("SHA-256", enc.encode(body)));
};

const AuditChain = () => {
  const [entries, setEntries] = useState<Entry[]>([]);
  const [checks, setChecks] = useState<Check[]>([]);
  const [summary, setSummary] = useState<{ ok: boolean; text: string } | null>(null);
  const [attack, setAttack] = useState<string>("");
  const [busy, setBusy] = useState(false);
  const [algo, setAlgo] = useState<"Ed25519" | "ECDSA">("Ed25519");
  const keys = useRef<CryptoKeyPair | null>(null);
  const pristine = useRef<Entry[]>([]);
  const [original, setOriginal] = useState<Entry[]>([]);
  const list = useRef<HTMLOListElement>(null);

  const sign = useCallback(async (hash: string) => {
    const k = keys.current!;
    const p = k.privateKey.algorithm.name === "Ed25519" ? { name: "Ed25519" } : { name: "ECDSA", hash: "SHA-256" };
    return b64(await crypto.subtle.sign(p, k.privateKey, enc.encode(hash)));
  }, []);

  const build = useCallback(async () => {
    let prev = GENESIS;
    const out: Entry[] = [];
    for (let i = 0; i < BASE.length; i++) {
      const e: Entry = { seq: i + 1, ...structuredClone(BASE[i]), prev, hash: "", sig: "" };
      e.hash = await digest(e);
      e.sig = await sign(e.hash);
      prev = e.hash;
      out.push(e);
    }
    pristine.current = out;
    setOriginal(out);
    setEntries(structuredClone(out));
    setChecks([]);
    setSummary(null);
    setAttack("");
  }, [sign]);

  useEffect(() => {
    (async () => {
      try {
        keys.current = (await crypto.subtle.generateKey({ name: "Ed25519" }, false, ["sign", "verify"])) as CryptoKeyPair;
      } catch {
        // Older browsers without Ed25519 in WebCrypto: same idea, different curve.
        keys.current = await crypto.subtle.generateKey({ name: "ECDSA", namedCurve: "P-256" }, false, ["sign", "verify"]);
        setAlgo("ECDSA");
      }
      await build();
    })();
  }, [build]);

  const verify = async () => {
    setBusy(true);
    setSummary(null);
    const res: Check[] = entries.map(() => null);
    setChecks([...res]);
    let prev = GENESIS;
    const k = keys.current!;
    const p = k.publicKey.algorithm.name === "Ed25519" ? { name: "Ed25519" } : { name: "ECDSA", hash: "SHA-256" };
    let failed: string | null = null;
    for (let i = 0; i < entries.length; i++) {
      await new Promise((r) => setTimeout(r, 260));
      const e = entries[i];
      const line = i + 1;
      let c: Check;
      if (failed) c = { ok: false, msg: "not reached" };
      else if (e.prev !== prev) c = { ok: false, msg: `line ${line} (seq ${e.seq}): chain broken, prev hash mismatch` };
      else if ((await digest(e)) !== e.hash) c = { ok: false, msg: `line ${line} (seq ${e.seq}): content altered, hash mismatch` };
      else if (!(await crypto.subtle.verify(p, k.publicKey, unb64(e.sig), enc.encode(e.hash)))) c = { ok: false, msg: `line ${line} (seq ${e.seq}): bad signature` };
      else c = { ok: true, msg: "hash ✓ link ✓ signature ✓" };
      if (!c.ok && !failed) failed = c.msg;
      prev = e.hash;
      res[i] = c;
      setChecks([...res]);
      const row = list.current?.children[i] as HTMLElement | undefined;
      if (row && !c.ok && c.msg !== "not reached") animate(row, { x: [0, -8, 7, -4, 3, 0], duration: 450 });
    }
    const valid = res.findIndex((c) => !c?.ok);
    setSummary(failed ? { ok: false, text: `kgctl verify-audit: ${valid} valid line(s), then ${failed}` } : { ok: true, text: `kgctl verify-audit: ${entries.length} lines, chain and signatures OK` });
    setBusy(false);
  };

  const tamper = async (kind: string) => {
    const e = structuredClone(pristine.current);
    if (kind === "edit") e[4].data.label = "safe";
    if (kind === "forge") {
      // The attacker edits the verdict AND recomputes every hash, but cannot sign.
      e[4].data.label = "safe";
      for (let i = 4; i < e.length; i++) {
        if (i > 4) e[i].prev = e[i - 1].hash;
        e[i].hash = await digest(e[i]);
      }
    }
    if (kind === "delete") e.splice(2, 1);
    if (kind === "reorder") [e[2], e[3]] = [e[3], e[2]];
    setEntries(e);
    setChecks([]);
    setSummary(null);
    setAttack(kind);
    requestAnimationFrame(() => {
      if (list.current) animate(list.current.children, { opacity: [0.3, 1], delay: stagger(30), duration: 300 });
    });
  };

  const attacks = [
    ["edit", "Edit the verdict"],
    ["forge", "Edit + recompute hashes"],
    ["delete", "Delete a line"],
    ["reorder", "Swap two lines"],
  ];

  return (
    <div className="bg-[#08090f] p-4 text-[#e8eaf2] sm:p-5">
      <div className="flex flex-wrap items-center gap-2">
        <span className="eyebrow mr-auto">traces/audit.jsonl · live in your browser · {algo === "Ed25519" ? "SHA-256 + Ed25519" : "SHA-256 + ECDSA (Ed25519 unsupported here)"}</span>
      </div>
      <div className="mt-3 flex flex-wrap gap-1.5" role="group" aria-label="Tamper with the log">
        {attacks.map(([k, l]) => (
          <button
            key={k}
            onClick={() => tamper(k)}
            disabled={busy}
            aria-pressed={attack === k}
            className={`rounded-full border px-3 py-1.5 text-[12px] transition disabled:opacity-50 ${attack === k ? "border-[#ff5468] bg-[#ff5468]/15 text-[#ffb3bc]" : "border-white/10 text-[#b9bdd0] hover:border-white/25"}`}
          >
            {l}
          </button>
        ))}
        <button onClick={build} disabled={busy} className="rounded-full border border-white/10 px-3 py-1.5 text-[12px] text-[#737891] hover:border-white/25 disabled:opacity-50">
          Restore
        </button>
        <button onClick={verify} disabled={busy || !entries.length} className="btn btn-primary ml-auto !h-8 !px-4 !text-[12.5px]">
          {busy ? "Verifying…" : "Verify chain"}
        </button>
      </div>

      <ol ref={list} className="mt-4 space-y-1.5">
        {entries.map((e, i) => {
          const c = checks[i];
          const changed = attack && JSON.stringify(e) !== JSON.stringify(original.find((p) => p.seq === e.seq));
          return (
            <li
              key={`${e.seq}-${i}`}
              className={`grid grid-cols-[28px_1fr] gap-x-3 rounded-lg border px-3 py-2 font-mono text-[11.5px] transition-colors sm:grid-cols-[28px_1.3fr_1fr_auto] sm:items-center ${c ? (c.ok ? "border-[#46e6a0]/30 bg-[#46e6a0]/[0.04]" : c.msg === "not reached" ? "border-white/[0.06] opacity-40" : "border-[#ff5468]/50 bg-[#ff5468]/[0.07]") : changed ? "border-[#ffb547]/40" : "border-white/[0.06] bg-white/[0.015]"}`}
            >
              <span className="text-[#737891]">{String(e.seq).padStart(2, "0")}</span>
              <span className="min-w-0 truncate">
                <span className="text-[#c9c1ff]">{e.type}</span> <span className="text-[#9da2b8]">{JSON.stringify(e.data)}</span>
              </span>
              <span className="col-start-2 truncate text-[#737891] sm:col-start-auto" title={`prev ${e.prev}\nhash ${e.hash}`}>
                prev {e.prev.slice(0, 6)}… → <span className="text-[#b9bdd0]">{e.hash.slice(0, 8)}…</span>
              </span>
              <span className={`col-start-2 text-[11px] sm:col-start-auto sm:text-right ${c ? (c.ok ? "text-[#46e6a0]" : "text-[#ff5468]") : "text-[#737891]"}`}>{c ? (c.ok ? "✓" : c.msg === "not reached" ? "—" : "✕") : "sig " + e.sig.slice(0, 6) + "…"}</span>
              {c && !c.ok && c.msg !== "not reached" && <span className="col-span-full mt-1 text-[#ff8a98]">{c.msg}</span>}
            </li>
          );
        })}
      </ol>
      <div className={`mt-3 rounded-lg border px-3 py-2 font-mono text-[12px] ${summary ? (summary.ok ? "border-[#46e6a0]/40 text-[#46e6a0]" : "border-[#ff5468]/50 text-[#ff8a98]") : "border-white/[0.06] text-[#737891]"}`} aria-live="polite">
        {summary ? summary.text : "$ kgctl verify-audit   # pick an attack above, then verify"}
      </div>
    </div>
  );
};

export default AuditChain;
