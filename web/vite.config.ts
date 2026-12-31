import tailwind from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'

export default defineConfig({
    plugins: [
        // The dashboard only ships the woff2 icon font.
        {
            name: 'icons-woff2-only',
            enforce: 'pre' as const,
            transform: (code: string, id: string) =>
                id.includes('@phosphor-icons/web') && id.endsWith('.css') ? code.replace(/,\s*url\([^)]*\) format\("(woff|truetype|svg)"\)/g, '') : undefined,
        },
        react(), tailwind()],
    server: { proxy: { '/api': process.env.SRAAKDOCK_URL ?? 'http://localhost:3000' } },
})
