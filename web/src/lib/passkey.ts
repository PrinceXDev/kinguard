"use client";

import { API, guardianPost, HttpError, storeSession, type Member, type Role } from "@/lib/kinguard";

// Browser side of the passkey ceremonies. The server sends base64url strings;
// WebAuthn wants ArrayBuffers, and the replies go back as base64url again.

const enc = (b: ArrayBuffer | null | undefined) => {
  if (!b) return "";
  let s = "";
  new Uint8Array(b).forEach((c) => (s += String.fromCharCode(c)));
  return btoa(s).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
};

const dec = (s: string) => {
  const b = atob(s.replace(/-/g, "+").replace(/_/g, "/") + "===".slice((s.length + 3) % 4));
  return Uint8Array.from(b, (c) => c.charCodeAt(0));
};

export function passkeysSupported() {
  return typeof window !== "undefined" && !!window.PublicKeyCredential && !!navigator.credentials;
}

async function post<T>(path: string, body: unknown): Promise<T> {
  const res = await fetch(API + path, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) });
  const json = await res.json().catch(() => ({}));
  if (!res.ok) throw new HttpError(res.status, json.error ?? `HTTP ${res.status}`);
  return json as T;
}

// The browser throws NotAllowedError for "cancelled" and "timed out" alike.
function friendly(e: unknown): Error {
  const name = (e as DOMException)?.name;
  if (name === "NotAllowedError") return new Error("The passkey prompt was cancelled or timed out.");
  if (name === "InvalidStateError") return new Error("This device already holds a Kinguard passkey for you.");
  if (name === "SecurityError") return new Error("Passkeys need the dashboard on its configured address (KG_WEB_ORIGIN).");
  return e instanceof Error ? e : new Error(String(e));
}

type Opts = Record<string, any>; // eslint-disable-line @typescript-eslint/no-explicit-any
type SessionReply = { token: string; role: Role; member: Member };

function getOptions(o: Opts): PublicKeyCredentialRequestOptions {
  return {
    ...o,
    challenge: dec(o.challenge),
    allowCredentials: (o.allowCredentials ?? []).map((c: Opts) => ({ ...c, id: dec(c.id) })),
  } as PublicKeyCredentialRequestOptions;
}

async function assert(o: Opts) {
  let cred: PublicKeyCredential;
  try {
    cred = (await navigator.credentials.get({ publicKey: getOptions(o) })) as PublicKeyCredential;
  } catch (e) {
    throw friendly(e);
  }
  const r = cred.response as AuthenticatorAssertionResponse;
  return { id: enc(cred.rawId), clientDataJSON: enc(r.clientDataJSON), authenticatorData: enc(r.authenticatorData), signature: enc(r.signature), userHandle: enc(r.userHandle) };
}

export type InviteInfo = { member: string; name: string; relationship: string; role: string; parent_name: string; expires_at: string };

export async function inviteInfo(code: string): Promise<InviteInfo> {
  const res = await fetch(API + "/api/passkeys/invite/" + encodeURIComponent(code));
  const json = await res.json().catch(() => ({}));
  if (!res.ok) throw new HttpError(res.status, json.error ?? `HTTP ${res.status}`);
  return json;
}

// enrol creates a passkey for the invited person and signs them in.
export async function enrol(code: string, label: string): Promise<SessionReply> {
  const { challenge_id, options: o } = await post<{ challenge_id: string; options: Opts }>("/api/passkeys/register/begin", { code });
  let cred: PublicKeyCredential;
  try {
    cred = (await navigator.credentials.create({
      publicKey: {
        ...o,
        challenge: dec(o.challenge),
        user: { ...o.user, id: dec(o.user.id) },
        excludeCredentials: (o.excludeCredentials ?? []).map((c: Opts) => ({ ...c, id: dec(c.id) })),
      } as unknown as PublicKeyCredentialCreationOptions,
    })) as PublicKeyCredential;
  } catch (e) {
    throw friendly(e);
  }
  const r = cred.response as AuthenticatorAttestationResponse;
  // getPublicKey() hands us SPKI directly, so the server needs no CBOR parser.
  if (typeof r.getPublicKey !== "function" || !r.getPublicKey()) throw new Error("This browser is too old to enrol a passkey. Try a current Chrome, Edge, Safari or Firefox.");
  const s = await post<SessionReply>("/api/passkeys/register/finish", {
    challenge_id,
    code,
    label,
    credential: {
      id: enc(cred.rawId),
      clientDataJSON: enc(r.clientDataJSON),
      authenticatorData: enc(r.getAuthenticatorData()),
      publicKey: enc(r.getPublicKey()),
      publicKeyAlgorithm: r.getPublicKeyAlgorithm(),
    },
  });
  storeSession(s.token, s.role, s.member);
  return s;
}

// signIn: no name to type. The browser offers this device's Kinguard passkey.
export async function signIn(): Promise<SessionReply> {
  const { challenge_id, options } = await post<{ challenge_id: string; options: Opts }>("/api/passkeys/login/begin", {});
  const credential = await assert(options);
  const s = await post<SessionReply>("/api/passkeys/login/finish", { challenge_id, credential });
  storeSession(s.token, s.role, s.member);
  return s;
}

// signed runs one decision that needs a fresh tap: begin issues a challenge
// bound to this exact action, the browser signs it, then the decision posts.
async function signed(begin: string, finish: string) {
  const { challenge_id, options } = await guardianPost(begin);
  const credential = await assert(options);
  return guardianPost(finish, { challenge_id, credential });
}

// approveFreeze: the signature covers this one freeze.
export function approveFreeze(actionId: string): Promise<{ by: string; name: string }> {
  return signed(`/api/actions/${actionId}/approve/begin`, `/api/actions/${actionId}/approve`);
}

// unfreezeCard: switching a card back on is signed too, bound to the ledger row.
export function unfreezeCard(ledgerId: string) {
  return signed(`/api/ledger/${ledgerId}/undo/begin`, `/api/ledger/${ledgerId}/undo`);
}
