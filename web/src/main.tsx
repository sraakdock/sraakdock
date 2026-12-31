import { MutationCache, QueryClient, QueryClientProvider, useQuery } from '@tanstack/react-query'
import { StrictMode, useEffect, useState, useSyncExternalStore } from 'react'
import { createRoot } from 'react-dom/client'
import { useTranslation } from 'react-i18next'
import { BrowserRouter, Link, NavLink, Route, Routes } from 'react-router-dom'
import { api, getToken, setToken, type Disk, type System } from './api'
import './i18n'
import './index.css'
import Account from './pages/Account'
import AppPage from './pages/AppPage'
import Apps from './pages/Apps'
import Cluster from './pages/Cluster'
import Login from './pages/Login'
import SystemPage from './pages/System'
import { Alert, Button } from './ui'

const theme = localStorage.getItem('sraakdock-theme') ?? (matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light')
document.documentElement.classList.toggle('dark', theme === 'dark')

// Every successful change refreshes what is on screen.
const client: QueryClient = new QueryClient({
    mutationCache: new MutationCache({ onSettled: () => client.invalidateQueries() }),
    defaultOptions: { queries: { retry: 1 } },
})

function subscribe(cb: () => void) {
    window.addEventListener('sraakdock-token', cb)
    return () => window.removeEventListener('sraakdock-token', cb)
}

function Shell() {
    const { t } = useTranslation()
    const [dark, setDark] = useState(theme === 'dark')
    const system = useQuery({ queryKey: ['system'], queryFn: () => api<System>('GET', '/system') })
    const disk = useQuery({ queryKey: ['disk'], queryFn: () => api<Disk>('GET', '/system/disk'), refetchInterval: 60000 })
    useEffect(() => {
        document.documentElement.classList.toggle('dark', dark)
        localStorage.setItem('sraakdock-theme', dark ? 'dark' : 'light')
    }, [dark])

    const nav = [
        ['/', t('Apps')],
        ['/cluster', t('Cluster')],
        ['/system', t('System')],
        ['/account', t('Account')],
    ]
    return (
        <>
            <header className="border-b border-slate-200 bg-white dark:border-slate-800 dark:bg-slate-900">
                <div className="mx-auto flex max-w-5xl flex-wrap items-center gap-4 px-4 py-3">
                    <Link to="/" className="text-lg font-semibold text-indigo-600 dark:text-indigo-400">sraakdock</Link>
                    <nav className="flex flex-1 gap-1">
                        {nav.map(([to, label]) => (
                            <NavLink key={to} to={to} end={to === '/'} className={({ isActive }) =>
                                `rounded-md px-3 py-1 text-sm ${isActive ? 'bg-slate-100 font-medium dark:bg-slate-800' : 'text-slate-500'}`}>
                                {label}
                            </NavLink>
                        ))}
                    </nav>
                    <Button kind="ghost" onClick={() => setDark(!dark)}>{dark ? t('Light') : t('Dark')}</Button>
                    <Button kind="ghost" onClick={() => api('POST', '/auth/logout').finally(() => setToken(''))}>{t('Log out')}</Button>
                </div>
            </header>
            <main className="mx-auto max-w-5xl space-y-4 px-4 py-6">
                {disk.data && disk.data.level !== 'ok' && (
                    <Alert kind={disk.data.level === 'critical' ? 'error' : 'warning'}>
                        {t('The disk is almost full. Free some space in System.')}
                    </Alert>
                )}
                {system.data && !system.data.rootDomain && (
                    <Alert kind="warning">{t('Set a root domain in System before using apps.')}</Alert>
                )}
                {system.data?.demoMode && <Alert kind="warning">{t('Demo mode: changes are disabled for visitors.')}</Alert>}
                <Routes>
                    <Route path="/" element={<Apps />} />
                    <Route path="/apps/:name" element={<AppPage />} />
                    <Route path="/cluster" element={<Cluster />} />
                    <Route path="/system" element={<SystemPage />} />
                    <Route path="/account" element={<Account />} />
                    <Route path="*" element={<Apps />} />
                </Routes>
            </main>
        </>
    )
}

function Root() {
    const token = useSyncExternalStore(subscribe, getToken)
    useEffect(() => { if (!token) client.clear() }, [token])
    return token ? <Shell /> : <Login />
}

createRoot(document.getElementById('root')!).render(
    <StrictMode>
        <QueryClientProvider client={client}>
            <BrowserRouter>
                <Root />
            </BrowserRouter>
        </QueryClientProvider>
    </StrictMode>,
)
