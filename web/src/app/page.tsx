import Landing from "@/components/landing/Landing";
import { searchIndex } from "@/lib/docs";

const Home = () => {
  return <Landing search={searchIndex()} />;
};

export default Home;
