import { MutationCache, QueryClient, QueryClientProvider, useQuery } from '@tanstack/react-query'
import { StrictMode, useEffect, useState, useSyncExternalStore } from 'react'
import { createRoot } from 'react-dom/client'
import { useTranslation } from 'react-i18next'
import { BrowserRouter, Link, NavLink, Route, Routes, useLocation } from 'react-router-dom'
import { api, getToken, setToken, type Disk, type System } from './api'
import './i18n'
import '@phosphor-icons/web/regular'
import './index.css'
import Account from './pages/Account'
import ProjectEnv from './pages/ProjectEnv'
import AppPage from './pages/AppPage'
import Apps from './pages/Apps'
import Cluster from './pages/Cluster'
import DatabasesPage, { DatabaseServerPage } from './pages/Databases'
import Login from './pages/Login'
import Setup, { type SetupState } from './pages/Setup'
import SystemPage from './pages/System'
import { Alert, Button, Icon, useTitle } from './ui'

// Dark unless the visitor or their system says otherwise.
const theme = localStorage.getItem('sraakdock-theme') ?? (matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark')
document.documentElement.dataset.theme = `sraak-${theme}`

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
        document.documentElement.dataset.theme = dark ? 'sraak-dark' : 'sraak-light'
        localStorage.setItem('sraakdock-theme', dark ? 'dark' : 'light')
    }, [dark])

    const nav = [
        ['/', t('Apps'), 'squares-four'],
        ['/databases', t('Databases'), 'database'],
        ['/cluster', t('Cluster'), 'hard-drives'],
        ['/system', t('System'), 'gear-six'],
        ['/account', t('Account'), 'user-circle'],
    ]
    // The tab is named after the app or database that is open, else the menu entry.
    const { pathname } = useLocation()
    const [, section, item] = pathname.split('/')
    useTitle(item ?? (nav.find(([to]) => to === `/${section}`) ?? nav[0])[1])

    return (
        <>
            <header className="navbar sticky top-0 z-20 min-h-14 border-b border-base-300 bg-base-100/90 backdrop-blur">
                <div className="mx-auto flex w-full max-w-5xl flex-wrap items-center gap-3 px-2">
                    <Link to="/" className="flex items-center gap-2 font-mono text-lg font-bold">
                        <img src="/favicon.svg" alt="" className="size-8" />
                        <span>sraak<span className="text-primary">dock</span></span>
                    </Link>
                    <nav className="hidden flex-1 sm:block">
                        <ul className="menu menu-horizontal menu-sm flex-nowrap gap-1 p-0">
                            {nav.map(([to, label, icon]) => (
                                <li key={to}>
                                    <NavLink to={to} end={to === '/'} className={({ isActive }) => (isActive ? 'menu-active' : '')}><Icon name={icon} className="text-base" />{label}</NavLink>
                                </li>
                            ))}
                        </ul>
                    </nav>
                    <label className="ml-auto flex cursor-pointer items-center gap-2 text-base">
                        <Icon name={dark ? 'moon' : 'sun'} />
                        <input type="checkbox" className="toggle toggle-xs toggle-primary" aria-label={t('Dark')} checked={dark} onChange={(e) => setDark(e.target.checked)} />
                    </label>
                    <Button kind="ghost" icon="sign-out" onClick={() => api('POST', '/auth/logout').finally(() => setToken(''))}>{t('Log out')}</Button>
                </div>
            </header>
            <main className="mx-auto max-w-5xl space-y-4 px-4 pt-6 pb-24 sm:pb-6">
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
                    <Route path="/projects/:id/env" element={<ProjectEnv />} />
                    <Route path="/databases" element={<DatabasesPage />} />
                    <Route path="/databases/:name" element={<DatabaseServerPage />} />
                    <Route path="/cluster" element={<Cluster />} />
                    <Route path="/system" element={<SystemPage />} />
                    <Route path="/account" element={<Account />} />
                    <Route path="*" element={<Apps />} />
                </Routes>
            </main>
            {/* On phones the menu sits at the bottom, within reach of a thumb. */}
            <nav className="dock z-30 border-t border-base-300 bg-base-100 sm:hidden">
                {nav.map(([to, label, icon]) => (
                    <NavLink key={to} to={to} end={to === '/'} className={({ isActive }) => (isActive ? 'dock-active text-primary' : '')}>
                        <Icon name={icon} className="text-xl" />
                        <span className="dock-label">{label}</span>
                    </NavLink>
                ))}
            </nav>
        </>
    )
}

function Root() {
    const token = useSyncExternalStore(subscribe, getToken)
    // Forget what was fetched when a session ends. This runs as the cleanup, so
    // it cannot throw away what the signed-out pages have started to fetch.
    useEffect(() => () => { if (token) client.clear() }, [token])
    return token ? <Shell /> : <Welcome />
}

// Without a session: the first-time setup on a new server, else the login.
function Welcome() {
    const { t } = useTranslation()
    const setup = useQuery({ queryKey: ['setup'], queryFn: () => api<SetupState>('GET', '/setup') })
    useTitle(setup.data ? (setup.data.needed ? t('Setup') : t('Log in')) : '')
    if (setup.isPending) return null
    return setup.data?.needed ? <Setup state={setup.data} /> : <Login />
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
