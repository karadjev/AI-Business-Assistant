/** A small, server-rendered chart shared by the dashboard and the public sample. */
export function DashboardPlot({points}:{points:{label:string;count:number}[]}) {
  const max = Math.max(1,...points.map(point=>point.count));
  const coordinates = points.map((point,index)=>`${index/(points.length-1)*600},${148-point.count/max*140}`).join(" ");
  return <div className="activity-plot" role="img" aria-label={points.map(point=>`${point.label}: ${point.count}`).join(", ")}>
    <svg viewBox="0 0 600 155" preserveAspectRatio="none" aria-hidden="true">
      {[0,1,2,3,4].map(y=><line key={y} x1="0" x2="600" y1={y*36+5} y2={y*36+5}/>)}
      <polygon points={`0,150 ${coordinates} 600,150`}/>
      <polyline points={coordinates}/>
    </svg>
    <div aria-hidden="true">{points.map(point=><span key={point.label}>{point.label}</span>)}</div>
  </div>;
}
