import {DemoCabinet} from "./DemoCabinet";

export const metadata = {title: "Демонстрационный кабинет", robots: {index: false, follow: false}};

export default function DemoPage() {
  return <DemoCabinet section="overview"/>;
}
