import {ThemeSwitch} from "@/components/ThemeSwitch";
import {Suspense} from "react";
import {Breadcrumbs} from "@/components/Breadcrumbs";
import {organizations,requireUser} from "@/lib/session";
import {Sidebar} from "@/components/Sidebar";
import {AccountMenu} from "@/components/AccountMenu";
import {AccountMFA} from "@/components/AccountMFA";
export const metadata = {robots:{index:false,follow:false}};
export default async function DashboardLayout({children}:{children:React.ReactNode}){
  const user=await requireUser();
  if(user.mfa_setup_required){
    return <main className="dashboard" id="main" tabIndex={-1}>
      <div className="account-bar"><AccountMenu name={user.display_name} email={user.email}/><ThemeSwitch/></div>
      <AccountMFA enabled={false}/>
    </main>;
  }
  const list=await organizations();
  return <div className="workspace"><Suspense><Sidebar organizations={list}/></Suspense><div className="dashboard" style={{flex:1}}><div className="account-bar"><Suspense><Breadcrumbs/></Suspense><div className="account-profile"><AccountMenu name={user.display_name} email={user.email}/><ThemeSwitch/></div></div>{children}</div></div>;
}
