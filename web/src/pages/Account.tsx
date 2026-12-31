import { useQuery } from '@tanstack/react-query'
import QRCode from 'qrcode'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { api, setToken, type System } from '../api'
import { Button, Card, Field, Status, useAction, Input, PageTitle } from '../ui'

export default function Account() {
    const { t } = useTranslation()
    return (
        <>
            <PageTitle>{t('Account')}</PageTitle>
            <Password />
            <TwoFactor />
        </>
    )
}

function Password() {
    const { t } = useTranslation()
    const [oldPassword, setOld] = useState('')
    const [newPassword, setNew] = useState('')
    const save = useAction(async () => {
        const res = await api<{ token: string }>('POST', '/auth/password', { oldPassword, newPassword })
        setToken(res.token)
        setOld('')
        setNew('')
    })
    return (
        <Card icon="password" title={t('Change password')}>
            <Field label={t('Current password')}><Input type="password" value={oldPassword} onChange={(e) => setOld(e.target.value)} /></Field>
            <Field label={t('New password')} hint={t('At least 8 characters. Other sessions are logged out.')}>
                <Input type="password" autoComplete="new-password" value={newPassword} onChange={(e) => setNew(e.target.value)} />
            </Field>
            <Button icon="password" disabled={!oldPassword || newPassword.length < 8 || save.busy} onClick={() => save.run()}>{t('Change password')}</Button>
            <Status action={save} done={t('Password changed.')} />
        </Card>
    )
}

function TwoFactor() {
    const { t } = useTranslation()
    const system = useQuery({ queryKey: ['system'], queryFn: () => api<System>('GET', '/system') })
    const [setup, setSetup] = useState<{ secret: string; qr: string } | null>(null)
    const [code, setCode] = useState('')
    const start = useAction(async () => {
        const res = await api<{ secret: string; uri: string }>('POST', '/auth/otp/setup')
        setSetup({ secret: res.secret, qr: await QRCode.toDataURL(res.uri) })
    })
    const confirmCode = useAction(async (action: 'enable' | 'disable') => {
        await api('POST', `/auth/otp/${action}`, { code })
        setSetup(null)
        setCode('')
    })
    const on = system.data?.otpEnabled
    return (
        <Card icon="shield-check" title={t('Two-factor login')}>
            <p className="text-sm">{on ? t('Two-factor login is on.') : t('Two-factor login is off.')}</p>
            {!on && !setup && <Button icon="shield-check" onClick={() => start.run()}>{t('Set up')}</Button>}
            {setup && !on && (
                <>
                    <p className="text-sm">{t('Scan with an authenticator app, then enter the code it shows.')}</p>
                    <img src={setup.qr} alt="QR" className="rounded" />
                    <code className="text-xs break-all">{setup.secret}</code>
                </>
            )}
            {(on || setup) && (
                <div className="flex gap-2">
                    <Input className="max-w-40" inputMode="numeric" placeholder={t('One-time code')} value={code} onChange={(e) => setCode(e.target.value)} />
                    <Button icon={on ? 'shield-slash' : 'shield-check'} kind={on ? 'danger' : 'primary'} disabled={code.length < 6} onClick={() => confirmCode.run(on ? 'disable' : 'enable')}>
                        {on ? t('Turn off') : t('Turn on')}
                    </Button>
                </div>
            )}
            <Status action={start} />
            <Status action={confirmCode} />
        </Card>
    )
}
