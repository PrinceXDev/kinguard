import { NextResponse, type NextRequest } from "next/server";

const api = process.env.NEXT_PUBLIC_KG_API ?? "http://127.0.0.1:8080";
const dev = process.env.NODE_ENV !== "production";

// A fresh nonce per request; Next reads it from the CSP header and stamps it on
// its own scripts. 'strict-dynamic' lets those scripts load their chunks.
// connect-src is pinned to the Kinguard API so the page cannot talk elsewhere.
export const proxy = (request: NextRequest) => {
  const nonce = Buffer.from(crypto.randomUUID()).toString("base64");
  const csp = [
    "default-src 'self'",
    `script-src 'self' 'nonce-${nonce}' 'strict-dynamic'${dev ? " 'unsafe-eval'" : ""}`,
    "style-src 'self' 'unsafe-inline'",
    "img-src 'self' data:",
    // Voice lab: playback of a recording made or chosen in this tab.
    "media-src 'self' blob:",
    "font-src 'self'",
    `connect-src 'self' ${api}${dev ? " ws:" : ""}`,
    "frame-ancestors 'none'",
    "base-uri 'self'",
    "form-action 'self'",
    "object-src 'none'",
  ].join("; ");

  const requestHeaders = new Headers(request.headers);
  requestHeaders.set("x-nonce", nonce);
  requestHeaders.set("Content-Security-Policy", csp);

  const response = NextResponse.next({ request: { headers: requestHeaders } });
  response.headers.set("Content-Security-Policy", csp);
  return response;
};

export const config = {
  matcher: [
    {
      source: "/((?!_next/static|_next/image|favicon.ico).*)",
      missing: [
        { type: "header", key: "next-router-prefetch" },
        { type: "header", key: "purpose", value: "prefetch" },
      ],
    },
  ],
};
