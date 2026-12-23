import {AuthExperience} from "@/components/AuthExperience";
import {EmailCodeForm, type RegistrationOptions} from "@/components/EmailCodeForm";
import {IdentityForm} from "@/components/IdentityForm";
import {apiBaseURL} from "@/lib/config";

export default async function Page({searchParams}: {searchParams:Promise<{method?:string}>}) {
  const {method} = await searchParams;
  if (method === "password") return <AuthExperience title="Войти в кабинет">
    <IdentityForm kind="login"/>
  </AuthExperience>;

  let options:RegistrationOptions = {email_code_enabled:false,legal:{version:"",terms:"",privacy:""}};
  try {
    const response = await fetch(`${apiBaseURL()}/api/v1/auth/registration-options`, {
      cache:"no-store", redirect:"error", signal:AbortSignal.timeout(3000),
    });
    if (response.ok) options = await response.json();
  } catch { /* Password login stays available when options cannot be loaded. */ }

  return <AuthExperience title="Добро пожаловать" description="Войдите или создайте аккаунт">
    <EmailCodeForm options={options}/>
  </AuthExperience>;
}
