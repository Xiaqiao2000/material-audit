import { existsSync } from 'node:fs'
import { fileURLToPath, URL } from 'node:url'
import { defineConfig, type Plugin } from 'vite'
import vue from '@vitejs/plugin-vue'

const EP_COMPONENTS_DIR = fileURLToPath(
  new URL('./node_modules/element-plus/es/components', import.meta.url),
)

/**
 * Rewrite named `El*` runtime imports from the `element-plus` barrel (e.g.
 * `import { ElMessage, ElMessageBox } from 'element-plus'`) to their exact ES
 * component subpaths so Rollup never traverses `element-plus/es/defaults.mjs`
 * and pulls in all 70+ unused Element Plus components.
 */
function elementPlusSubpathTreeShake(): Plugin {
  const barrelImportRe = /import\s*\{([^}]+)\}\s*from\s*['"]element-plus['"]\s*;?/g

  return {
    name: 'element-plus-subpath-tree-shake',
    transform(code, id) {
      if (id.includes('node_modules') || !code.includes('element-plus')) return null
      let changed = false
      const next = code.replace(barrelImportRe, (full, specList: string) => {
        const specs = specList
          .split(',')
          .map((s) => s.trim())
          .filter(Boolean)
        if (!specs.length) return full

        const rewritten: string[] = []
        const remaining: string[] = []

        for (const spec of specs) {
          const m = /^El([A-Z][A-Za-z0-9]*)(?:\s+as\s+([A-Za-z0-9_$]+))?$/.exec(spec)
          if (!m) {
            remaining.push(spec)
            continue
          }
          const kebab = m[1]
            .replace(/([a-z0-9])([A-Z])/g, '$1-$2')
            .toLowerCase()
          const targetFile = `${EP_COMPONENTS_DIR}/${kebab}/index.mjs`
          if (existsSync(targetFile)) {
            const importClause = m[2] ? `El${m[1]} as ${m[2]}` : `El${m[1]}`
            rewritten.push(`import { ${importClause} } from 'element-plus/es/components/${kebab}/index'`)
          } else {
            remaining.push(spec)
          }
        }

        if (!rewritten.length) return full
        changed = true
        if (remaining.length) {
          rewritten.push(`import { ${remaining.join(', ')} } from 'element-plus'`)
        }
        return rewritten.join('\n')
      })

      return changed ? { code: next, map: null } : null
    },
  }
}

export default defineConfig({
  base: '/',
  plugins: [vue(), elementPlusSubpathTreeShake()],
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url)),
    },
  },
  server: {
    host: '127.0.0.1',
    port: 5173,
    strictPort: true,
    proxy: {
      '/api': {
        target: 'http://127.0.0.1:8080',
        changeOrigin: true,
      },
    },
  },
  build: {
    outDir: 'dist',
    assetsDir: 'assets',
    emptyOutDir: true,
    sourcemap: false,
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (!id.includes('node_modules')) return undefined
          if (
            id.includes('/node_modules/vue/') ||
            id.includes('/node_modules/@vue/') ||
            id.includes('/node_modules/vue-router/') ||
            id.includes('/node_modules/pinia/')
          ) {
            return 'vendor-vue'
          }
          if (
            id.includes('/node_modules/element-plus/') ||
            id.includes('/node_modules/@element-plus/') ||
            id.includes('/node_modules/@floating-ui/') ||
            id.includes('/node_modules/dayjs/') ||
            id.includes('/node_modules/lodash-unified/') ||
            id.includes('/node_modules/lodash-es/') ||
            id.includes('/node_modules/async-validator/') ||
            id.includes('/node_modules/normalize-wheel-es/') ||
            id.includes('/node_modules/memoize-one/') ||
            id.includes('/node_modules/@ctrl/tinycolor/')
          ) {
            return 'vendor-element'
          }
          return undefined
        },
      },
    },
  },
})
