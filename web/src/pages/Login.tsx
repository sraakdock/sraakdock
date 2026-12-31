import { useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { api, setToken } from '../api'
import { Button, Card, Field, Status, useAction } from '../ui'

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
        <div className="mx-auto mt-24 max-w-sm px-4">
            <Card title="sraakdock">
                <form onSubmit={submit} className="space-y-3">
                    <Field label={t('Password')}>
                        <input type="password" autoFocus value={password} onChange={(e) => setPassword(e.target.value)} />
                    </Field>
                    {needOtp && (
                        <Field label={t('One-time code')}>
                            <input inputMode="numeric" autoComplete="one-time-code" autoFocus value={otp} onChange={(e) => setOtp(e.target.value)} />
                        </Field>
                    )}
                    <Button type="submit" disabled={login.busy} className="w-full">{t('Log in')}</Button>
                    <Status action={login} />
                </form>
            </Card>
        </div>
    )
}
