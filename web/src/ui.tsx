// React components over daisyUI classes.
import { useMutation } from '@tanstack/react-query'
import type { ButtonHTMLAttributes, InputHTMLAttributes, ReactNode, SelectHTMLAttributes, TextareaHTMLAttributes } from 'react'
import { useTranslation } from 'react-i18next'

const kinds = {
    primary: 'btn-primary',
    secondary: 'btn-outline',
    danger: 'btn-error',
    ghost: 'btn-ghost',
}

export function Button({ kind = 'primary', className = '', ...props }: ButtonHTMLAttributes<HTMLButtonElement> & { kind?: keyof typeof kinds }) {
    return <button type="button" {...props} className={`btn btn-sm ${kinds[kind]} ${className}`} />
}

export function Input({ className = '', type, ...props }: InputHTMLAttributes<HTMLInputElement>) {
    const base = type === 'file' ? 'file-input' : 'input'
    return <input type={type} {...props} className={`${base} ${base}-sm w-full font-mono ${className}`} />
}

export function Select({ className = '', ...props }: SelectHTMLAttributes<HTMLSelectElement>) {
    return <select {...props} className={`select select-sm w-full font-mono ${className}`} />
}

export function TextArea({ className = '', ...props }: TextareaHTMLAttributes<HTMLTextAreaElement>) {
    return <textarea spellCheck={false} {...props} className={`textarea w-full font-mono text-xs leading-5 ${className}`} />
}

export function Card({ title, actions, children }: { title?: ReactNode; actions?: ReactNode; children: ReactNode }) {
    return (
        <section className="card card-border border-base-300 bg-base-100">
            <div className="card-body gap-3 p-4">
                {(title || actions) && (
                    <div className="flex flex-wrap items-center justify-between gap-2">
                        <h2 className="card-title text-sm"><span className="text-primary">#</span>{title}</h2>
                        <div className="flex gap-2">{actions}</div>
                    </div>
                )}
                {children}
            </div>
        </section>
    )
}

export function Field({ label, hint, children }: { label: ReactNode; hint?: ReactNode; children: ReactNode }) {
    return (
        <label className="block space-y-1">
            <span className="text-xs font-medium opacity-80">{label}</span>
            {children}
            {hint && <span className="block text-xs opacity-60">{hint}</span>}
        </label>
    )
}

export function Check({ label, checked, onChange, disabled }: { label: ReactNode; checked: boolean; onChange: (v: boolean) => void; disabled?: boolean }) {
    return (
        <label className="flex cursor-pointer items-center gap-2 text-sm">
            <input type="checkbox" className="toggle toggle-sm toggle-primary" checked={checked} disabled={disabled} onChange={(e) => onChange(e.target.checked)} />
            {label}
        </label>
    )
}

export function Alert({ kind = 'error', children }: { kind?: 'error' | 'warning' | 'success'; children: ReactNode }) {
    const colors = { error: 'alert-error', warning: 'alert-warning', success: 'alert-success' }
    return <div role="alert" className={`alert alert-soft ${colors[kind]} py-2 text-sm`}>{children}</div>
}

const tones: Record<string, string> = {
    success: 'badge-success',
    running: 'badge-success',
    ready: 'badge-success',
    deployed: 'badge-primary',
    failed: 'badge-error',
    rejected: 'badge-error',
    building: 'badge-warning',
    queued: 'badge-warning',
}

export function Pill({ value }: { value: string }) {
    return <span className={`badge badge-soft badge-sm ${tones[value] ?? ''}`}>{value}</span>
}

/** Terminal style window for logs and commands. */
export function Terminal({ title, children }: { title: string; children: ReactNode }) {
    return (
        <div className="overflow-hidden rounded-box border border-base-300 bg-neutral text-neutral-content">
            <div className="flex items-center gap-1.5 border-b border-white/10 px-3 py-1.5">
                <span className="size-2.5 rounded-full bg-[#f47272]" />
                <span className="size-2.5 rounded-full bg-[#f2c45a]" />
                <span className="size-2.5 rounded-full bg-[#5fd39a]" />
                <span className="ml-2 font-mono text-xs opacity-60">{title}</span>
            </div>
            <pre className="max-h-96 overflow-auto p-3 text-xs leading-5 break-all whitespace-pre-wrap">{children}</pre>
        </div>
    )
}

/** Runs one change and keeps its progress and error. */
export function useAction<A = void>(fn: (arg: A) => Promise<unknown>, onDone?: () => void) {
    const m = useMutation({ mutationFn: fn, onSuccess: onDone })
    return { run: (arg: A) => m.mutate(arg), busy: m.isPending, ok: m.isSuccess, error: m.error?.message }
}

export function Status({ action, done }: { action: { busy: boolean; ok: boolean; error?: string }; done?: string }) {
    const { t } = useTranslation()
    if (action.busy) return <p className="flex items-center gap-2 text-sm opacity-70"><span className="loading loading-spinner loading-xs" />{t('Working...')}</p>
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
            <Button kind="secondary" onClick={() => onChange([...items, { ...blank }])}>+ {add}</Button>
        </div>
    )
}

export const bytes = (n: number) => (n >= 1 << 30 ? `${(n / (1 << 30)).toFixed(1)} GB` : `${Math.round(n / (1 << 20))} MB`)
