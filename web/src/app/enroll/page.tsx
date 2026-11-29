"use client";

import Link from "next/link";
import { useEffect, useState, useSyncExternalStore } from "react";
import { enrol, inviteInfo, passkeysSupported, type InviteInfo } from "@/lib/passkey";

// The invite code rides in the URL fragment, which browsers never send to a
// server, so it stays out of every access log between here and the daemon.
const subscribeHash = (cb: () => void) => {
  window.addEventListener("hashchange", cb);
  return () => window.removeEventListener("hashchange", cb);
};
const readHash = () => window.location.hash.replace(/^#/, "");

const defaultLabel = () => {
  if (typeof navigator === "undefined") return "my device";
  const ua = navigator.userAgent;
  if (/iPhone/.test(ua)) return "iPhone";
  if (/iPad/.test(ua)) return "iPad";
  if (/Android/.test(ua)) return "Android phone";
  if (/Mac OS X/.test(ua)) return "Mac";
  if (/Windows/.test(ua)) return "Windows PC";
  return "my device";
};

const Enroll = () => {
  const code = useSyncExternalStore(subscribeHash, readHash, () => "");
  const [info, setInfo] = useState<InviteInfo | null>(null);
  const [loadErr, setLoadErr] = useState<{ code: string; msg: string } | null>(null);
  const [label, setLabel] = useState(defaultLabel);
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState("");
  const [done, setDone] = useState(false);

  useEffect(() => {
    if (!code) return;
    inviteInfo(code)
      .then(setInfo)
      .catch((e) => setLoadErr({ code, msg: (e as Error).message }));
  }, [code]);

  // After success the code is dropped from the URL, so a blank code is only a
  // problem before enrolment.
  const problem = done ? "" : !code ? "This link is missing its invite code. Ask a guardian for a new one." : loadErr?.code === code ? loadErr.msg : "";

  return (
    <main className="grid min-h-screen place-items-center p-4">
      <div className="panel w-full max-w-md p-6">
        <div className="flex items-center gap-3">
          <svg viewBox="0 0 32 32" className="h-9 w-9" aria-hidden>
            <path d="M16 2 L28 7 V15 C28 23 22 28 16 30 C10 28 4 23 4 15 V7 Z" fill="none" stroke="var(--accent)" strokeWidth="2" />
            <path d="M10 16 l4 4 l8 -9" fill="none" stroke="var(--green)" strokeWidth="2.4" strokeLinecap="round" />
          </svg>
          <div className="text-lg font-bold tracking-[0.18em]">KINGUARD</div>
        </div>

        {problem ? (
          <p role="alert" className="mt-6 text-red-300">
            {problem}
          </p>
        ) : done ? (
          <div className="mt-6">
            <h1 className="text-2xl font-semibold">You&apos;re set, {info?.name}.</h1>
            <p className="mt-2 text-muted">
              Your passkey is saved on this device and you&apos;re signed in. When Kinguard asks to freeze {info?.parent_name}&apos;s card, approving it takes one tap, and the log records that it was you.
            </p>
            <Link href="/dashboard" className="mt-5 inline-block rounded-lg bg-[var(--accent)] px-4 py-2 font-semibold text-white">
              Open the dashboard
            </Link>
          </div>
        ) : !info ? (
          <p className="mt-6 text-muted">Checking your invite…</p>
        ) : (
          <form
            className="mt-6"
            onSubmit={async (e) => {
              e.preventDefault();
              if (busy) return;
              setBusy(true);
              setErr("");
              try {
                await enrol(code, label);
                setDone(true);
                history.replaceState(null, "", "/enroll"); // the code is spent; drop it from history
              } catch (e2) {
                setErr((e2 as Error).message);
              } finally {
                setBusy(false);
              }
            }}
          >
            <h1 className="text-2xl font-semibold">Hi {info.name}</h1>
            <p className="mt-2 text-muted">
              You&apos;ve been invited as {info.role === "guardian" ? "a guardian" : "family"} for {info.parent_name}. Create a passkey so that when you approve freezing a card, Kinguard knows it was really you.
            </p>
            <ul className="mt-4 space-y-1.5 text-sm text-muted">
              <li>🔒 Your fingerprint, face or PIN never leaves this device.</li>
              <li>🧾 Each approval is signed by your passkey and kept in the audit log.</li>
              <li>⏱ This invite works once and expires at {new Date(info.expires_at).toLocaleTimeString()}.</li>
            </ul>
            <label className="mt-5 block text-sm">
              <span className="label">Name this device</span>
              <input
                value={label}
                maxLength={40}
                onChange={(e) => setLabel(e.target.value)}
                className="mt-1 w-full rounded-lg border border-line bg-black/40 px-3 py-2 text-sm outline-none focus:border-[var(--accent)]"
              />
            </label>
            {!passkeysSupported() && <p className="mt-3 text-sm text-amber-300">This browser can&apos;t create passkeys. Try a current Chrome, Edge, Safari or Firefox.</p>}
            {err && (
              <p role="alert" className="mt-3 text-sm text-red-300">
                {err}
              </p>
            )}
            <button disabled={busy || !passkeysSupported()} className="mt-5 w-full rounded-lg bg-[var(--accent)] px-4 py-2.5 font-semibold text-white disabled:opacity-50">
              {busy ? "Waiting for your device…" : "Create my passkey"}
            </button>
          </form>
        )}
      </div>
    </main>
  );
};

export default Enroll;
