import Landing from "@/components/landing/Landing";
import { searchIndex } from "@/lib/docs";

export default function Home() {
  return <Landing search={searchIndex()} />;
}
