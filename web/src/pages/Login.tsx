import { useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { api, setToken } from '../api'
import { Button, Card, Field, Status, useAction, Input } from '../ui'

export default function Login() {
    const { t } = useTranslation()
    const [password, setPassword] = useState('')
    const [otp, setOtp] = useState('')
    const [needOtp, setNeedOtp] = useState(false)
    const login = useAction(async () => {
        const res = await api<{ token?: string; otpRequired?: boolean }>('POST', '/auth/login', { password, otp })
        if (res.otpRequired) setNeedOtp(true)
        if (res.token) setToken(res.token)
    })
    const submit = (e: FormEvent) => {
        e.preventDefault()
        login.run()
    }
    return (
        <div className="mx-auto mt-20 max-w-sm space-y-4 px-4">
            <div className="flex flex-col items-center gap-2">
                <img src="/favicon.svg" alt="" className="size-20" />
                <h1 className="text-2xl font-bold">sraak<span className="text-primary">dock</span></h1>
                <p className="font-mono text-xs opacity-60">$ {t('ship containers to your own servers')}</p>
            </div>
            <Card icon="lock-key" title={t('Log in')}>
                <form onSubmit={submit} className="space-y-3">
                    <Field label={t('Password')}>
                        <Input type="password" autoFocus value={password} onChange={(e) => setPassword(e.target.value)} />
                    </Field>
                    {needOtp && (
                        <Field label={t('One-time code')}>
                            <Input inputMode="numeric" autoComplete="one-time-code" autoFocus value={otp} onChange={(e) => setOtp(e.target.value)} />
                        </Field>
                    )}
                    <Button type="submit" icon="sign-in" disabled={login.busy} className="w-full">{t('Log in')}</Button>
                    <Status action={login} />
                </form>
            </Card>
        </div>
    )
}
