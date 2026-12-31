import { useMutation } from '@tanstack/react-query'
import type { ButtonHTMLAttributes, ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

const kinds = {
    primary: 'bg-indigo-600 text-white hover:bg-indigo-500',
    secondary: 'border border-slate-300 hover:bg-slate-100 dark:border-slate-700 dark:hover:bg-slate-800',
    danger: 'bg-red-600 text-white hover:bg-red-500',
    ghost: 'text-slate-500 hover:text-slate-900 dark:hover:text-slate-100',
}

export function Button({ kind = 'primary', className = '', ...props }: ButtonHTMLAttributes<HTMLButtonElement> & { kind?: keyof typeof kinds }) {
    return <button type="button" {...props} className={`cursor-pointer rounded-md px-3 py-1.5 text-sm font-medium whitespace-nowrap disabled:cursor-default disabled:opacity-50 ${kinds[kind]} ${className}`} />
}

export function Card({ title, actions, children }: { title?: ReactNode; actions?: ReactNode; children: ReactNode }) {
    return (
        <section className="rounded-lg border border-slate-200 bg-white p-4 dark:border-slate-800 dark:bg-slate-900">
            {(title || actions) && (
                <div className="mb-3 flex items-center justify-between gap-2">
                    <h2 className="font-semibold">{title}</h2>
                    <div className="flex gap-2">{actions}</div>
                </div>
            )}
            <div className="space-y-3">{children}</div>
        </section>
    )
}

export function Field({ label, hint, children }: { label: ReactNode; hint?: ReactNode; children: ReactNode }) {
    return (
        <label className="block space-y-1">
            <span className="text-sm font-medium">{label}</span>
            {children}
            {hint && <span className="block text-xs text-slate-500">{hint}</span>}
        </label>
    )
}

export function Check({ label, checked, onChange, disabled }: { label: ReactNode; checked: boolean; onChange: (v: boolean) => void; disabled?: boolean }) {
    return (
        <label className="flex items-center gap-2 text-sm">
            <input type="checkbox" checked={checked} disabled={disabled} onChange={(e) => onChange(e.target.checked)} />
            {label}
        </label>
    )
}

export function Alert({ kind = 'error', children }: { kind?: 'error' | 'warning' | 'success'; children: ReactNode }) {
    const colors = {
        error: 'border-red-300 bg-red-50 text-red-800 dark:border-red-900 dark:bg-red-950 dark:text-red-200',
        warning: 'border-amber-300 bg-amber-50 text-amber-800 dark:border-amber-900 dark:bg-amber-950 dark:text-amber-200',
        success: 'border-emerald-300 bg-emerald-50 text-emerald-800 dark:border-emerald-900 dark:bg-emerald-950 dark:text-emerald-200',
    }
    return <div role="alert" className={`rounded-md border px-3 py-2 text-sm ${colors[kind]}`}>{children}</div>
}

const tones: Record<string, string> = {
    success: 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950 dark:text-emerald-300',
    running: 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950 dark:text-emerald-300',
    ready: 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950 dark:text-emerald-300',
    failed: 'bg-red-100 text-red-800 dark:bg-red-950 dark:text-red-300',
    building: 'bg-amber-100 text-amber-800 dark:bg-amber-950 dark:text-amber-300',
}

export function Pill({ value }: { value: string }) {
    return <span className={`rounded-full px-2 py-0.5 text-xs ${tones[value] ?? 'bg-slate-100 text-slate-600 dark:bg-slate-800 dark:text-slate-300'}`}>{value}</span>
}

/** Runs one change and keeps its progress and error. */
export function useAction<A = void>(fn: (arg: A) => Promise<unknown>, onDone?: () => void) {
    const m = useMutation({ mutationFn: fn, onSuccess: onDone })
    return { run: (arg: A) => m.mutate(arg), busy: m.isPending, ok: m.isSuccess, error: m.error?.message }
}

export function Status({ action, done }: { action: { busy: boolean; ok: boolean; error?: string }; done?: string }) {
    const { t } = useTranslation()
    if (action.busy) return <p className="text-sm text-slate-500">{t('Working...')}</p>
    if (action.error) return <Alert>{action.error}</Alert>
    if (action.ok && done) return <Alert kind="success">{done}</Alert>
    return null
}

/** An editable list of rows. */
export function Rows<T>({ items, onChange, blank, render, add }: {
    items: T[]
    onChange: (items: T[]) => void
    blank: T
    add: string
    render: (item: T, set: (patch: Partial<T>) => void) => ReactNode
}) {
    const { t } = useTranslation()
    return (
        <div className="space-y-2">
            {items.map((item, i) => (
                <div key={i} className="flex flex-wrap items-center gap-2 sm:flex-nowrap">
                    {render(item, (patch) => onChange(items.map((x, j) => (j === i ? { ...x, ...patch } : x))))}
                    <Button kind="ghost" onClick={() => onChange(items.filter((_, j) => j !== i))}>{t('Remove')}</Button>
                </div>
            ))}
            <Button kind="secondary" onClick={() => onChange([...items, { ...blank }])}>{add}</Button>
        </div>
    )
}

export const bytes = (n: number) => (n >= 1 << 30 ? `${(n / (1 << 30)).toFixed(1)} GB` : `${Math.round(n / (1 << 20))} MB`)
