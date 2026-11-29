"use client";

import { useEffect, useState } from "react";
import { apiGet, guardianPost, useAuth, useToken, type AgentInfo } from "@/lib/kinguard";

type Row = { id: string; member_key: string; name: string; role: string; label: string; created_at: string; last_used_at?: string };
type Invite = { name: string; url: string; expires_at: string };
type Check = { seq: number; decision: string; action_id: string; by: string; name?: string; proof: string; ok: boolean; problem?: string };
type Verify = { chain_ok: boolean; chain_error?: string; checks: Check[] };

const ago = (iso?: string) => {
  if (!iso) return "never used";
  const m = Math.round((Date.now() - new Date(iso).getTime()) / 60000);
  return m < 1 ? "used just now" : m < 60 ? `used ${m} min ago` : m < 2880 ? `used ${Math.round(m / 60)} h ago` : `used ${Math.round(m / 1440)} days ago`;
};

// Who can approve a freeze, and with which passkey. Each person enrols their
// own, so the audit log can say who approved rather than "the token".
const Passkeys = ({ family, tick, onNeedToken, onFlash }: { family?: AgentInfo["family"]; tick: number; onNeedToken: () => boolean; onFlash: (m: string) => void }) => {
  const [rows, setRows] = useState<Row[]>([]);
  const [locked, setLocked] = useState(false);
  const [invite, setInvite] = useState<Invite | null>(null);
  const [err, setErr] = useState("");
  const [bump, setBump] = useState(0);
  const [verify, setVerify] = useState<Verify | null>(null);
  const [verifying, setVerifying] = useState(false);
  const token = useToken();
  const auth = useAuth();

  useEffect(() => {
    const ctl = new AbortController();
    apiGet<{ passkeys: Row[]; token_locked: boolean }>("/api/passkeys", ctl.signal)
      .then((j) => {
        setRows(j.passkeys ?? []);
        setLocked(j.token_locked);
      })
      .catch(() => {});
    return () => ctl.abort();
  }, [tick, token, bump]);

  const makeInvite = async (member: string) => {
    if (!onNeedToken()) return;
    try {
      setErr("");
      setInvite(await guardianPost("/api/passkeys/invite", { member }));
    } catch (e) {
      setErr((e as Error).message);
    }
  };

  const revoke = async (r: Row) => {
    if (!onNeedToken()) return;
    if (!window.confirm(`Revoke ${r.name}'s passkey "${r.label}"? They are signed out at once and need a new invite.`)) return;
    try {
      setErr("");
      await guardianPost(`/api/passkeys/${r.id}/revoke`);
      onFlash(`Revoked ${r.name}'s passkey`);
      setBump((b) => b + 1);
    } catch (e) {
      setErr((e as Error).message);
    }
  };

  // Re-checks every signed decision from the audit log alone, the same check
  // as `kgctl verify-approvals`.
  const runVerify = async () => {
    setVerifying(true);
    try {
      setErr("");
      setVerify(await apiGet<Verify>("/api/approvals/verify"));
    } catch (e) {
      setErr((e as Error).message);
    } finally {
      setVerifying(false);
    }
  };

  const members = family ?? [];

  return (
    <div className="panel p-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="label">Who can approve · passkeys</span>
        <span
          className="rounded-full px-3 py-1 font-mono text-[10.5px] tracking-widest"
          title={locked ? "Approvals need a person's passkey. The shared token can still pull the kill switch." : "No guardian has a passkey yet, so the shared token still approves freezes."}
          style={{ background: locked ? "rgba(79,240,160,0.12)" : "rgba(255,190,90,0.12)", color: locked ? "var(--green)" : "var(--amber)" }}
        >
          {locked ? "SHARED TOKEN RETIRED" : "SHARED TOKEN STILL APPROVES"}
        </span>
      </div>

      <div className="mt-3 grid grid-cols-1 gap-3 md:grid-cols-2 xl:grid-cols-3">
        {members.map((m) => {
          const keys = rows.filter((r) => r.member_key === m.Key);
          const me = auth.member?.key === m.Key;
          return (
            <div key={m.Key} className="rounded-lg border border-line bg-black/20 p-3">
              <div className="flex items-center justify-between gap-2">
                <div>
                  <div className="font-semibold">
                    {m.Name} {me && <span className="font-mono text-[10px] text-emerald-300">· you</span>}
                  </div>
                  <div className="font-mono text-[10.5px] uppercase text-muted">{m.Role}</div>
                </div>
                <button onClick={() => makeInvite(m.Key)} className="rounded-md border border-line px-2 py-1 text-xs hover:bg-white/5">
                  {keys.length ? "Add device" : "Invite"}
                </button>
              </div>
              {keys.length === 0 ? (
                // Once the token is retired, someone without a passkey can only reject,
                // so the escalation ladder cannot collect an approval from them.
                <p className="mt-2 text-xs" style={{ color: locked ? "var(--amber)" : "var(--muted)" }}>
                  {locked
                    ? `⚠ No passkey: ${m.Name} can reject a freeze from Telegram but cannot approve one. Invite them so the escalation ladder can reach someone who can.`
                    : `No passkey yet${m.Role === "guardian" ? ": approvals from them can't carry their name." : "."}`}
                </p>
              ) : (
                <ul className="mt-2 space-y-1.5">
                  {keys.map((k) => (
                    <li key={k.id} className="flex items-center justify-between gap-2 text-xs">
                      <span>
                        🔑 {k.label} <span className="text-muted">· {ago(k.last_used_at)}</span>
                      </span>
                      <button onClick={() => revoke(k)} className="text-muted hover:text-red-300" title="Revoke this passkey" aria-label={`Revoke passkey ${k.label}`}>
                        revoke
                      </button>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          );
        })}
      </div>

      {invite && (
        <div className="mt-3 rounded-lg border border-[var(--accent)]/50 bg-[var(--accent)]/10 p-3 text-sm">
          <div>
            One-time link for <b>{invite.name}</b>. It works once, until {new Date(invite.expires_at).toLocaleTimeString()}. Send it to them privately; they open it on the device that will hold the passkey.
          </div>
          <div className="mt-2 flex gap-2">
            <input readOnly value={invite.url} onFocus={(e) => e.currentTarget.select()} className="min-w-0 flex-1 rounded-md border border-line bg-black/40 px-2 py-1.5 font-mono text-xs" aria-label="Invite link" />
            <button
              onClick={() => navigator.clipboard?.writeText(invite.url).then(() => onFlash("Invite link copied"))}
              className="rounded-md bg-[var(--accent)] px-3 py-1.5 text-xs font-semibold text-white"
            >
              Copy
            </button>
            <button onClick={() => setInvite(null)} className="rounded-md px-2 text-xs text-muted hover:bg-white/5">
              Close
            </button>
          </div>
        </div>
      )}
      <div className="mt-4 border-t border-line pt-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div>
            <div className="text-sm font-semibold">Signed decisions</div>
            <div className="text-xs text-muted">Re-checks every approval and unfreeze from the signed audit log alone: who signed, with which key, over exactly which action.</div>
          </div>
          <button onClick={runVerify} disabled={verifying} className="rounded-md bg-[var(--accent)] px-3 py-1.5 text-xs font-semibold text-white disabled:opacity-50">
            {verifying ? "Checking…" : "Verify signatures"}
          </button>
        </div>
        {verify && (
          <div className="mt-3 space-y-1.5">
            <div className="font-mono text-[11px]" style={{ color: verify.chain_ok ? "var(--green)" : "var(--red)" }}>
              {verify.chain_ok ? "✓ audit chain intact" : `✗ audit chain broken: ${verify.chain_error}`}
            </div>
            {verify.checks.length === 0 && <p className="text-xs text-muted">No approvals or unfreezes yet.</p>}
            {verify.checks.map((c) => {
              const who = c.name ?? c.by;
              const verb = c.decision === "unfreeze" ? "unfroze" : "approved";
              const color = !c.ok ? "var(--red)" : c.proof === "passkey" ? "var(--green)" : "var(--muted)";
              return (
                <div key={c.seq} className="flex flex-wrap items-center gap-2 rounded-md bg-black/25 px-3 py-1.5 font-mono text-[11px]">
                  <span style={{ color }}>{!c.ok ? "✗" : c.proof === "passkey" ? "✓" : "–"}</span>
                  <span>#{c.seq}</span>
                  <span>
                    {who} {verb} {c.action_id}
                  </span>
                  <span className="text-muted">
                    {!c.ok ? c.problem : c.proof === "passkey" ? "passkey signature verified" : `via ${c.proof}, no per-person signature`}
                  </span>
                </div>
              );
            })}
          </div>
        )}
      </div>
      {err && <p className="mt-2 text-xs text-red-400">{err}</p>}
    </div>
  );
};

export default Passkeys;
