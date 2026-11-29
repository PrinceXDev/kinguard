import type { Metadata } from "next";

export const metadata: Metadata = { title: "Dashboard", robots: { index: false } };

const DashboardLayout = ({ children }: LayoutProps<"/dashboard">) => {
  return children;
};

export default DashboardLayout;
