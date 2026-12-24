"use client";
import {useId,useState} from "react";

type Point={label:string;count:number};
// Each curve stays between adjacent samples. Pointer, touch and keyboard expose exact values.
export function DashboardPlot({points,unit=""}:{points:Point[];unit?:string}) {
  const id=useId();
  const [selected,setSelected]=useState<number|null>(null);
  if(!points.length)return null;
  const max=Math.max(1,...points.map(p=>p.count));
  const xy=points.map(({count},i)=>({x:points.length===1?300:i*600/(points.length-1),y:145-count/max*123}));
  const path=xy.reduce((d,p,i)=>{
    if(!i)return "M"+p.x+" "+p.y;
    const prev=xy[i-1],mid=(prev.x+p.x)/2;
    return d+" C "+mid+" "+prev.y+", "+mid+" "+p.y+", "+p.x+" "+p.y;
  },"");
  const format=(n:number)=>n.toLocaleString("ru-RU")+unit;
  const last=points.length-1;
  const current=selected===null?last:Math.min(selected,last);
  const position={left:xy[current].x/6+"%",top:xy[current].y/1.5+"%"};
  return <div className="aba-chart" role="group" aria-label="Данные по дням">
    <div className="aba-chart-field" onPointerLeave={e=>{if(e.pointerType==="mouse") setSelected(null);}}>
      <svg viewBox="0 0 600 150" preserveAspectRatio="none" aria-hidden="true">
        <defs><linearGradient id={id} x1="0" x2="0" y1="0" y2="1">
          <stop offset="0%" stopColor="currentColor" stopOpacity=".23"/><stop offset="100%" stopColor="currentColor" stopOpacity=".015"/>
        </linearGradient></defs>
        {[22,63,104,145].map(y=><line key={y} x1="0" x2="600" y1={y} y2={y} stroke="var(--border)" strokeDasharray="4 5"/>)}
        <path d={path+" L600 145 L0 145Z"} fill={"url(#"+id+")"}/>
        <path d={path} fill="none" stroke="currentColor" strokeWidth="2.8" strokeLinecap="round" vectorEffect="non-scaling-stroke"/>
      </svg>
      <span className="aba-chart-dot" style={position}/>
      {selected!==null&&<span className="aba-chart-value" data-align={current===0?"start":current===last?"end":"middle"} style={position} aria-hidden="true">{points[current].label} · {format(points[current].count)}</span>}
      <input type="range" min={0} max={last} step={1} value={current} aria-label="День на графике"
        aria-valuetext={points[current].label+" · "+format(points[current].count)}
        onFocus={()=>setSelected(current)} onBlur={()=>setSelected(null)}
        onPointerMove={event=>{
          if(event.pointerType!=="mouse")return;
          const rect=event.currentTarget.getBoundingClientRect();
          setSelected(Math.max(0,Math.min(last,Math.round((event.clientX-rect.left)/rect.width*last))));
        }}
        onKeyDown={event=>{if(event.key==="Escape")setSelected(null);}}
        onChange={event=>setSelected(Number(event.currentTarget.value))}/>
    </div>
    <div className="aba-chart-labels">{points.map((point,i)=><span key={point.label} data-active={current===i}>{point.label}<span className="sr-only"> {format(point.count)}</span></span>)}</div>
  </div>;
}
