import {notFound} from "next/navigation";
import {DemoCabinet, sections} from "../DemoCabinet";

export const dynamicParams = false;
export const metadata = {title: "Демонстрационный кабинет", robots: {index: false, follow: false}};

export function generateStaticParams() {
  return sections.filter(item => item.id !== "overview").map(item => ({section: item.id}));
}

export default async function DemoSection({params}: {params: Promise<{section: string}>}) {
  const {section} = await params;
  const item = sections.find(item => item.id === section && item.id !== "overview");
  if (!item) notFound();
  return <DemoCabinet section={item.id}/>;
}
