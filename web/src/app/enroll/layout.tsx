import type { Metadata } from "next";

export const metadata: Metadata = { title: "Set up your passkey", robots: { index: false } };

export default function EnrollLayout({ children }: LayoutProps<"/enroll">) {
  return children;
}
