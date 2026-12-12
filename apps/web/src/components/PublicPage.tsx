import Link from "next/link";
import type {ReactNode} from "react";
import {Icon} from "./ProductUI";

export function PublicPage({title, description, children}: {title:string;description:string;children:ReactNode}) {
  return <main className="public-page" id="main" tabIndex={-1}>
    <header className="public-intro"><h1>{title}</h1><p>{description}</p></header>
    {children}
  </main>;
}

export function PublicAction({href, children, primary = false}: {href:string;children:ReactNode;primary?:boolean}) {
  return <Link prefetch={false} href={href} className={`button ${primary ? "primary" : "secondary"}`}>
    {children}<Icon name="arrow"/>
  </Link>;
}
