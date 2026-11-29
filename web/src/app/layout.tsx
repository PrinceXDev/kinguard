import type { Metadata, Viewport } from "next";
import { headers } from "next/headers";
import { Geist, Geist_Mono, Instrument_Serif } from "next/font/google";
import "./globals.css";
import "./site.css";

const geistSans = Geist({ variable: "--font-geist-sans", subsets: ["latin"] });
const geistMono = Geist_Mono({ variable: "--font-geist-mono", subsets: ["latin"] });
const serif = Instrument_Serif({ variable: "--font-serif", subsets: ["latin"], weight: "400", style: ["normal", "italic"] });

export const metadata: Metadata = {
  metadataBase: new URL(process.env.NEXT_PUBLIC_SITE_URL ?? "http://localhost:3000"),
  title: { default: "Kinguard — scams are prompt injection aimed at humans", template: "%s — Kinguard" },
  description:
    "An unattended agent that stands between an older parent and every scam that reaches them by email, voicemail or text. It catches the scam, checks it, protects the money and tells the family.",
  openGraph: { type: "website", siteName: "Kinguard" },
  twitter: { card: "summary_large_image" },
};

export const viewport: Viewport = { themeColor: "#07080d", colorScheme: "dark light" };

// Runs before paint so the docs theme never flashes. Needs the per-request CSP nonce.
const themeScript = `try{var t=localStorage.getItem("kg-theme");if(t)document.documentElement.dataset.theme=t}catch(e){}`;

// Reading headers() also opts every route into per-request rendering, which nonces need.
const RootLayout = async ({ children }: LayoutProps<"/">) => {
  const nonce = (await headers()).get("x-nonce") ?? undefined;
  return (
    <html lang="en" className={`${geistSans.variable} ${geistMono.variable} ${serif.variable} h-full antialiased`} suppressHydrationWarning>
      <head>
        <script nonce={nonce} dangerouslySetInnerHTML={{ __html: themeScript }} />
      </head>
      <body className="min-h-full font-sans">{children}</body>
    </html>
  );
};

export default RootLayout;
