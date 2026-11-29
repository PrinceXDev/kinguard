import type { Metadata } from "next";

export const metadata: Metadata = { title: "Set up your passkey", robots: { index: false } };

const EnrollLayout = ({ children }: LayoutProps<"/enroll">) => {
  return children;
};

export default EnrollLayout;
