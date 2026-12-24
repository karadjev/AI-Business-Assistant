import {BrandMark} from "./BrandMark";
export function AuthExperience({title, description, children}: {title:string; description?:string; children:React.ReactNode}) {
  return <main id="main" tabIndex={-1} className="auth-experience">
    <div className="auth-art">
      <span className="auth-brand"><BrandMark/></span>
      <p className="auth-art-title">Ваш бизнес.<br/>Ваши решения.</p>
      <p>Клиенты, задачи и команда в одном рабочем пространстве.</p>
    </div>
    <div className="auth-panel"><div className="auth-content">
      <h1>{title}</h1>
      {description && <p className="lead">{description}</p>}
      {children}
    </div></div>
  </main>;
}
