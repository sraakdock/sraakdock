import { api } from './api'
// React components over daisyUI classes.
import { useMutation } from '@tanstack/react-query'
import { useState, useEffect, useLayoutEffect, useRef, type ButtonHTMLAttributes, InputHTMLAttributes, ReactNode, SelectHTMLAttributes, TextareaHTMLAttributes } from 'react'
import { useTranslation } from 'react-i18next'

/** A Phosphor icon; decorative, so the text next to it carries the meaning. */
export function Icon({ name, className = '' }: { name: string; className?: string }) {
    return <i aria-hidden="true" className={`ph ph-${name} ${className}`} />
}

const kinds = {
    primary: 'btn-primary',
    secondary: 'btn-outline',
    danger: 'btn-error',
    ghost: 'btn-ghost',
}

export function Button({ kind = 'primary', icon, className = '', children, ...props }: ButtonHTMLAttributes<HTMLButtonElement> & { kind?: keyof typeof kinds; icon?: string }) {
    return (
        <button type="button" {...props} className={`btn btn-sm ${kinds[kind]} ${className}`}>
            {icon && <Icon name={icon} className="text-base" />}
            {children}
        </button>
    )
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

export function Card({ title, icon = 'hash', actions, children }: { title?: ReactNode; icon?: string; actions?: ReactNode; children: ReactNode }) {
    return (
        <section className="card card-border border-base-300 bg-base-100">
            <div className="card-body gap-3 p-4">
                {(title || actions) && (
                    <div className="flex flex-wrap items-center justify-between gap-2">
                        <h2 className="card-title text-sm"><Icon name={icon} className="text-lg text-primary" />{title}</h2>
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
    const icons = { error: 'x-circle', warning: 'warning', success: 'check-circle' }
    return (
        <div role="alert" className={`alert alert-soft ${colors[kind]} py-2 text-sm`}>
            <Icon name={icons[kind]} className="text-lg" />
            <span>{children}</span>
        </div>
    )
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
    starting: 'badge-warning',
}

const marks: Record<string, string> = {
    success: 'check',
    running: 'play',
    ready: 'check',
    deployed: 'rocket-launch',
    failed: 'x',
    rejected: 'x',
    building: 'hammer',
    queued: 'clock',
    starting: 'clock',
    shutdown: 'stop',
    HTTPS: 'lock-simple',
}

export function Pill({ value }: { value: string }) {
    return (
    <span className={`badge badge-soft badge-sm ${tones[value] ?? ''}`}>
        {marks[value] && <Icon name={marks[value]} />}
        {value}
    </span>
    )
}

/** Terminal style window for logs and commands. */
/** With follow, the view stays at the newest line unless the reader has scrolled up. */
export function Terminal({ title, follow, children }: { title: string; follow?: boolean; children: ReactNode }) {
    const body = useRef<HTMLPreElement>(null)
    const atEnd = useRef(true)
    useLayoutEffect(() => {
        if (follow && atEnd.current && body.current) body.current.scrollTop = body.current.scrollHeight
    }, [follow, children])
    return (
        <div className="overflow-hidden rounded-box border border-base-300 bg-neutral text-neutral-content">
            <div className="flex items-center gap-1.5 border-b border-white/10 px-3 py-1.5">
                <span className="size-2.5 rounded-full bg-[#f47272]" />
                <span className="size-2.5 rounded-full bg-[#f2c45a]" />
                <span className="size-2.5 rounded-full bg-[#5fd39a]" />
                <span className="ml-2 flex items-center gap-1.5 font-mono text-xs opacity-60"><Icon name="terminal-window" />{title}</span>
            </div>
            <pre ref={body} onScroll={(e) => { const el = e.currentTarget; atEnd.current = el.scrollHeight - el.scrollTop - el.clientHeight < 16 }}
                className="max-h-96 overflow-auto p-3 text-xs leading-5 break-all whitespace-pre-wrap">{children}</pre>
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
export function Rows<T>({ items, onChange, blank, render, add, hidden }: {
    items: T[]
    onChange: (items: T[]) => void
    blank: T
    add: string
    render: (item: T, set: (patch: Partial<T>) => void) => ReactNode
    /** Leaves an item out of view without removing it. */
    hidden?: (item: T) => boolean
}) {
    const { t } = useTranslation()
    return (
        <div className="space-y-2">
            {items.map((item, i) => !hidden?.(item) && (
                <div key={i} className="flex flex-wrap items-center gap-2 sm:flex-nowrap">
                    {render(item, (patch) => onChange(items.map((x, j) => (j === i ? { ...x, ...patch } : x))))}
                    <Button kind="ghost" icon="trash" onClick={() => onChange(items.filter((_, j) => j !== i))}>{t('Remove')}</Button>
                </div>
            ))}
            <Button kind="secondary" icon="plus" onClick={() => onChange([...items, { ...blank }])}>{add}</Button>
        </div>
    )
}

export const bytes = (n: number) => (n >= 1 << 30 ? `${(n / (1 << 30)).toFixed(1)} GB` : `${Math.round(n / (1 << 20))} MB`)

/** A pop-up window. Closes on Escape, the close button or a click outside. */
export function Modal({ title, icon, onClose, children }: { title: ReactNode; icon: string; onClose: () => void; children: ReactNode }) {
    const { t } = useTranslation()
    const ref = useRef<HTMLDialogElement>(null)
    useEffect(() => { if (!ref.current?.open) ref.current?.showModal() }, [])
    return (
        <dialog ref={ref} className="modal modal-bottom sm:modal-middle" onClose={onClose}>
            <div className="modal-box space-y-3 border border-base-300">
                <div className="flex items-center justify-between gap-2">
                    <h3 className="flex items-center gap-2 font-bold"><Icon name={icon} className="text-lg text-primary" />{title}</h3>
                    <Button kind="ghost" aria-label={t('Close')} onClick={onClose}><Icon name="x" /></Button>
                </div>
                {children}
            </div>
            <form method="dialog" className="modal-backdrop"><button aria-label={t('Close')} /></form>
        </dialog>
    )
}

/** A button that restarts a service once confirmed. path is the API path of an app or a database server. */
export function Restart({ path, warning, disabled }: { path: string; warning: string; disabled?: boolean }) {
    const { t } = useTranslation()
    const [open, setOpen] = useState(false)
    return (
        <>
            <Button kind="secondary" icon="arrow-clockwise" disabled={disabled} onClick={() => setOpen(true)}>{t('Restart')}</Button>
            {open && <RestartDialog path={path} warning={warning} onClose={() => setOpen(false)} />}
        </>
    )
}

function RestartDialog({ path, warning, onClose }: { path: string; warning: string; onClose: () => void }) {
    const { t } = useTranslation()
    const restart = useAction(() => api('POST', `${path}/restart`), onClose)
    return (
        <Modal icon="arrow-clockwise" title={t('Restart')} onClose={onClose}>
            <p className="text-sm opacity-70">{warning}</p>
            <Button icon="arrow-clockwise" className="w-full" disabled={restart.busy} onClick={() => restart.run()}>{t('Restart')}</Button>
            <Status action={restart} />
        </Modal>
    )
}

export function CopyButton({ value, label }: { value: string; label: string }) {
    // Remembers what was copied, so the tick goes away when the value changes.
    const [copied, setCopied] = useState('')
    return (
        <button type="button" className="btn btn-ghost btn-sm btn-square" aria-label={label} title={label} disabled={!value}
            onClick={() => navigator.clipboard.writeText(value).then(() => setCopied(value))}>
            <Icon name={value && copied === value ? 'check' : 'copy'} className="text-base" />
        </button>
    )
}

export function PageTitle({ children }: { children: ReactNode }) {
    return <h1 className="text-xl font-bold">{children}</h1>
}

/** Names the browser tab after the page. */
export function useTitle(title: string) {
    useEffect(() => { document.title = title ? `${title} · sraakdock` : 'sraakdock' }, [title])
}
