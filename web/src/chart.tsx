import { useState } from 'react'

export type Line = { name: string; color: string; values: number[] }

/** A small time series chart with a crosshair that reads out every line. */
export function TimeChart({ times, lines, max, format, label }: {
    times: number[]
    lines: Line[]
    max: number
    format: (v: number) => string
    label: string
}) {
    const [hover, setHover] = useState<number | null>(null)
    const end = times[times.length - 1] ?? 0
    const span = end - (times[0] ?? 0) || 1
    const x = (i: number) => ((times[i] - times[0]) / span) * 100
    const y = (v: number) => 100 - (Math.min(v, max) / max) * 100
    const path = (values: number[]) => values.map((v, i) => `${i ? 'L' : 'M'}${x(i).toFixed(2)} ${y(v).toFixed(2)}`).join('')
    const at = hover !== null && hover < times.length ? hover : null
    const ago = (t: number) => `${Math.round((end - t) / 1000)}s`

    return (
        <div>
            <div className="flex justify-between font-mono text-[10px] opacity-60"><span>{format(max)}</span></div>
            <div className="relative h-24 border-b border-base-300"
                onPointerLeave={() => setHover(null)}
                onPointerMove={(e) => {
                    const box = e.currentTarget.getBoundingClientRect()
                    const want = times[0] + ((e.clientX - box.left) / box.width) * span
                    let best = 0
                    times.forEach((t, i) => { if (Math.abs(t - want) < Math.abs(times[best] - want)) best = i })
                    setHover(best)
                }}>
                <div className="absolute inset-x-0 top-0 border-t border-base-300/60" />
                <div className="absolute inset-x-0 top-1/2 border-t border-base-300/60" />
                <svg viewBox="0 0 100 100" preserveAspectRatio="none" className="absolute inset-0 size-full overflow-visible" role="img" aria-label={label}>
                    {times.length > 1 && lines.map((l) => (
                        <g key={l.name}>
                            {lines.length === 1 && <path d={`${path(l.values)}L100 100L0 100Z`} fill={l.color} opacity={0.12} />}
                            <path d={path(l.values)} fill="none" stroke={l.color} strokeWidth={2} strokeLinejoin="round" vectorEffect="non-scaling-stroke" />
                        </g>
                    ))}
                </svg>
                {at !== null && (
                    <>
                        <div className="pointer-events-none absolute inset-y-0 border-l border-base-content/40" style={{ left: `${x(at)}%` }} />
                        <div className="pointer-events-none absolute top-1 z-10 rounded-field border border-base-300 bg-base-100 px-2 py-1 text-xs whitespace-nowrap shadow"
                            style={x(at) > 50 ? { right: `${100 - x(at) + 2}%` } : { left: `${x(at) + 2}%` }}>
                            <div className="opacity-60">-{ago(times[at])}</div>
                            {lines.map((l) => (
                                <div key={l.name} className="flex items-center gap-1.5">
                                    <span className="h-0.5 w-3" style={{ background: l.color }} />
                                    <span className="font-mono font-bold">{format(l.values[at])}</span>
                                    <span className="opacity-60">{l.name}</span>
                                </div>
                            ))}
                        </div>
                    </>
                )}
            </div>
            <div className="flex justify-between font-mono text-[10px] opacity-60">
                <span>{times.length > 1 ? `-${ago(times[0])}` : ''}</span><span>0s</span>
            </div>
        </div>
    )
}
