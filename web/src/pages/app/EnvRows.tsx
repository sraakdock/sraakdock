import { useTranslation } from 'react-i18next'
import { type App } from '../../api'
import { Check, Input, Rows } from '../../ui'

type Env = App['envVars']

/** The variables of one app. saved is what the server has; items is being edited. */
export default function EnvRows({ saved, items, onChange, hidden }: {
    saved: Env
    items: Env
    onChange: (items: Env) => void
    hidden?: (item: Env[number]) => boolean
}) {
    const { t } = useTranslation()
    return (
        <Rows items={items} onChange={onChange} hidden={hidden} blank={{ key: '', value: '', secret: false }} add={t('Add variable')}
            render={(e, patch) => {
                // A saved secret can be replaced but not read or turned back into a plain variable.
                const kept = !!e.secret && saved.some((x) => x.secret && x.key === e.key)
                return (
                    <>
                        <Input placeholder="KEY" value={e.key} onChange={(x) => patch({ key: x.target.value })} />
                        <Input type={e.secret ? 'password' : 'text'} autoComplete={e.secret ? 'new-password' : 'off'}
                            placeholder={kept ? (saved.some((x) => x.unset && x.key === e.key) ? t('not set') : t('unchanged')) : t('value')} value={e.value} onChange={(x) => patch({ value: x.target.value })} />
                        <Check label={t('Secret')} checked={!!e.secret} disabled={kept} onChange={(secret) => patch({ secret })} />
                    </>
                )
            }} />
    )
}
