// @ts-nocheck
import React from 'react'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import api from '../services/api'

export default function Settings() {
  const qc = useQueryClient()
  const cfg = useQuery({
    queryKey: ['config-yaml'],
    queryFn: async () => {
      console.log('Fetching YAML configuration from API...')
      const res = await api.get('/api/v1/config/yaml')
      console.log('API response data:', res.data)
      // endpoint returns { status: 'ok', data: {...} }
      return (res.data && res.data.data) ? res.data.data : (res.data || {})
    },
    staleTime: 0, // Always fetch fresh data
    cacheTime: 0, // Don't cache
  })

  const [form, setForm] = React.useState<any>({})
  const [lastSaved, setLastSaved] = React.useState<any>(null)
  const [errors, setErrors] = React.useState<string[]>([])
  const [toast, setToast] = React.useState<string | null>(null)

  // Clear cache on component mount to ensure fresh data
  React.useEffect(() => {
    console.log('Settings component mounted, clearing cache...')
    qc.invalidateQueries({ queryKey: ['config-yaml'] })
    qc.refetchQueries({ queryKey: ['config-yaml'] })
  }, [qc])

  // Manual refresh function for testing
  const refreshConfig = () => {
    console.log('Manual refresh triggered')
    qc.invalidateQueries({ queryKey: ['config-yaml'] })
    qc.refetchQueries({ queryKey: ['config-yaml'] })
  }

  const flattenConfig = (d: any) => {
    if (!d || typeof d !== 'object') return {}
    const flat: any = {}
    // Support both nested (`prowlarr.url`) and flat (`pUrl`) formats returned by backend
    if (d.pUrl !== undefined || d.pKey !== undefined || d.pTags !== undefined) {
      flat.pUrl = d.pUrl ?? ''
      flat.pKey = d.pKey ?? ''
      flat.pTags = Array.isArray(d.pTags) ? d.pTags.join(',') : (d.pTags ?? '')
    } else if (d.prowlarr && typeof d.prowlarr === 'object') {
      flat.pUrl = d.prowlarr.url ?? ''
      flat.pKey = d.prowlarr.apiKey ?? ''
      flat.pTags = Array.isArray(d.prowlarr.tags) ? d.prowlarr.tags.join(',') : (d.prowlarr.tags ?? '')
    } else {
      flat.pUrl = ''
      flat.pKey = ''
      flat.pTags = ''
    }
    // Trakt can be nested or flat
    if (d.traktApiKey !== undefined) {
      flat.traktApiKey = d.traktApiKey ?? ''
    } else if (d.trakt && typeof d.trakt === 'object') {
      flat.traktApiKey = d.trakt.apiKey ?? ''
    } else {
      flat.traktApiKey = ''
    }
    // SSL: accept flat keys or nested object
    if (d.SSL_ENABLED !== undefined || d.HOST_IP !== undefined) {
      flat.SSL_ENABLED = d.SSL_ENABLED ?? false
      flat.HOST_IP = d.HOST_IP ?? ''
    } else if (d.ssl && typeof d.ssl === 'object') {
      flat.SSL_ENABLED = d.ssl.enabled ?? false
      flat.HOST_IP = d.ssl.host_ip ?? ''
    } else {
      flat.SSL_ENABLED = false
      flat.HOST_IP = ''
    }
    // Downloads: accept flat or nested
    if (d.ENABLE_DOWNLOADS !== undefined || d.DOWNLOAD_TAGS !== undefined) {
      flat.ENABLE_DOWNLOADS = d.ENABLE_DOWNLOADS ?? false
      flat.DOWNLOAD_TAGS = d.DOWNLOAD_TAGS ?? ''
      flat.SEED_RATIO_LIMIT = d.SEED_RATIO_LIMIT ?? ''
      flat.SEED_IDLE_LIMIT_MINUTES = d.SEED_IDLE_LIMIT_MINUTES ?? ''
      flat.AUTO_DELETE_COMPLETED = d.AUTO_DELETE_COMPLETED ?? false
      flat.CLEANUP_INTERVAL_MINUTES = d.CLEANUP_INTERVAL_MINUTES ?? ''
    } else if (d.downloads && typeof d.downloads === 'object') {
      flat.ENABLE_DOWNLOADS = d.downloads.enabled ?? false
      flat.DOWNLOAD_TAGS = d.downloads.tags ?? ''
      flat.SEED_RATIO_LIMIT = d.SEED_RATIO_LIMIT ?? ''
      flat.SEED_IDLE_LIMIT_MINUTES = d.SEED_IDLE_LIMIT_MINUTES ?? ''
      flat.AUTO_DELETE_COMPLETED = d.AUTO_DELETE_COMPLETED ?? false
      flat.CLEANUP_INTERVAL_MINUTES = d.CLEANUP_INTERVAL_MINUTES ?? ''
    } else {
      flat.ENABLE_DOWNLOADS = false
      flat.DOWNLOAD_TAGS = ''
      flat.SEED_RATIO_LIMIT = ''
      flat.SEED_IDLE_LIMIT_MINUTES = ''
      flat.AUTO_DELETE_COMPLETED = false
      flat.CLEANUP_INTERVAL_MINUTES = ''
    }
    flat.TRANSMISSION_URL = d.transmission?.url ?? ''
    flat.TRANSMISSION_USER = d.transmission?.username ?? ''
    flat.TRANSMISSION_PASS = d.transmission?.password ?? ''
    flat.minRes = d.minRes ?? ''
    flat.maxRes = d.maxRes ?? ''
    flat.minSize = d.minSize ?? ''
    flat.maxSize = d.maxSize ?? ''
    flat.minSeeders = d.minSeeders ?? ''
    flat.excludedQualities = d.excludedQualities ?? ''
    flat.searchTimeout = d.searchTimeout ?? ''
    flat.logLevel = d.logLevel ?? ''
    return flat
  }

  React.useEffect(() => {
    console.log('Query state changed:')
    console.log('  - isLoading:', cfg.isLoading)
    console.log('  - isFetching:', cfg.isFetching)
    console.log('  - isError:', cfg.isError)
    console.log('  - data:', cfg.data)
    console.log('  - error:', cfg.error)

    if (!cfg.data) return
    let d = cfg.data
    console.log('Configuration data received (raw):', d)
    console.log('Configuration data type (raw):', typeof d)

    // Normalize string payloads
    if (typeof d === 'string') {
      try { d = JSON.parse(d) } catch { console.error('Failed to parse config string from server'); return }
    }
    if (!d || typeof d !== 'object') return
    const flat = flattenConfig(d)
    const hasImportantFields = flat.pUrl || flat.SSL_ENABLED !== undefined || flat.ENABLE_DOWNLOADS !== undefined || flat.logLevel
    if (lastSaved && (Object.keys(flat).length === 0 || !hasImportantFields)) {
      setForm(lastSaved)
    } else {
      setForm(flat)
    }
  }, [cfg.data, lastSaved])

  const save = useMutation({
    mutationFn: async (body: any) => {
      console.log('Saving YAML configuration:', body)
      const res = await api.post('/api/v1/config/yaml', body)
      console.log('Save response:', res.data)
      return res.data
    },
    onSuccess: (data: any) => {
      console.log('Configuration saved successfully:', data)
      setLastSaved({ ...form })

      // If server returned effective saved YAML data, apply it immediately into the form
      const serverData = data && (data.data || data)
      if (serverData) {
        let sd = serverData
        if (typeof sd === 'string') {
          try { sd = JSON.parse(sd) } catch (e) { sd = null }
        }
        if (sd && typeof sd === 'object') {
          const newFlat = flattenConfig(sd)
          setForm(newFlat)
          setToast('Saved and applied')
        } else {
          setToast('Saved')
        }
      } else {
        setToast('Saved')
      }

      // Still refresh cached config in background (keeps in sync)
      setTimeout(() => {
        qc.invalidateQueries({ queryKey: ['config-yaml'] })
      }, 500)
    },
    onError: (error: any) => {
      console.error('Configuration save failed:', error)
      console.error('Error details:', error.response?.data || error.message)
    },
  })

  function validateForm() {
    const errs: string[] = []

    // Prowlarr URL/API key dependency
    const pUrl = (form.pUrl || '').trim()
    const pKey = (form.pKey || '').trim()
    if ((pUrl && !pKey) || (!pUrl && pKey)) {
      errs.push('Prowlarr URL and API Key must be provided together')
    }
    if (pUrl) {
      try { new URL(pUrl) } catch { errs.push('Prowlarr URL is invalid') }
    }

    // SSL / HOST_IP validation
    if (form.SSL_ENABLED) {
      const host = (form.HOST_IP || '').trim()
      if (!host) errs.push('HOST_IP is required when SSL is enabled')
      else {
        const parts = host.split('.')
        if (parts.length !== 4 || parts.some(p => isNaN(Number(p)) || Number(p) < 0 || Number(p) > 255)) {
          errs.push('HOST_IP must be a valid IPv4 address')
        }
      }
    }

    // Numeric validations (if provided)
    const numFields: Array<[string,string,number?,number?]> = [
      ['minSize','Min Size (GB)',0,1000],
      ['maxSize','Max Size (GB)',0,10000],
      ['minSeeders','Min Seeders',0,100000],
      ['searchTimeout','Search Timeout (s)',1,600],
      ['SEED_RATIO_LIMIT','Seed Ratio Limit',0,100],
      ['SEED_IDLE_LIMIT_MINUTES','Seed Idle Limit (minutes)',0,525600],
      ['CLEANUP_INTERVAL_MINUTES','Cleanup Interval (minutes)',0,525600],
    ]
    for (const [k,label,min,max] of numFields) {
      const v = form[k]
      if (v !== undefined && v !== '') {
        const n = Number(v)
        if (isNaN(n)) errs.push(`${label} must be a number`)
        else {
          if (min !== undefined && n < (min as number)) errs.push(`${label} must be >= ${min}`)
          if (max !== undefined && n > (max as number)) errs.push(`${label} must be <= ${max}`)
        }
      }
    }

    setErrors(errs)
    return errs.length === 0
  }

  function handleSaveClick() {
    if (!validateForm()) return
    save.mutate(form)
  }

  const set = (k: string, v: any) => setForm((prev: any) => ({ ...prev, [k]: v }))
  const buildUserData = () => {
    const ud: any = {}
    const keys = ['pUrl','pKey','pTags','minRes','maxRes','minSize','maxSize','minSeeders','excludedQualities','searchTimeout','sortMethod']
    keys.forEach(k => { if (form[k] !== undefined && form[k] !== '') ud[k] = form[k] })
    return ud
  }
  const sslDomain = React.useMemo(() => {
    if (form.SSL_ENABLED && form.HOST_IP) {
      try { return `${String(form.HOST_IP).split('.').join('-')}.my.local-ip.co` } catch { /* ignore */ }
    }
    return window.location.host
  }, [form.SSL_ENABLED, form.HOST_IP])
  const manifestURL = React.useMemo(() => {
    const ud = buildUserData()
    const encoded = encodeURIComponent(JSON.stringify(ud))
    return `https://${sslDomain}/${encoded}/manifest.json`
  }, [form, sslDomain])
  const baseManifestURL = React.useMemo(() => `https://${sslDomain}/manifest.json`, [sslDomain])
  const stremioLink = React.useMemo(() => `stremio://${sslDomain}/${encodeURIComponent(JSON.stringify(buildUserData()))}/manifest.json`, [form, sslDomain])
  const httpsOrigin = React.useMemo(() => `https://${sslDomain}`, [sslDomain])

  return (
    <div>
      <h2>Settings</h2>

      {cfg.isLoading ? <div>Loading…</div> : (
        <div style={{ display: 'grid', gap: 12, maxWidth: 700 }}>
          <Section title="Prowlarr">
            <Row label="URL"><Input value={form.pUrl||''} onChange={e=>set('pUrl', e.target.value)} placeholder="http://prowlarr:9696"/></Row>
            <Row label="API Key"><Input value={form.pKey||''} onChange={e=>set('pKey', e.target.value)} /></Row>
            <Row label="Tags (comma)"><Input value={form.pTags||''} onChange={e=>set('pTags', e.target.value)} /></Row>
          </Section>

          <Section title="Filtering">
            <Row label="Min Resolution">
              <Input value={form.minRes||''} onChange={e=>set('minRes', e.target.value)} placeholder="720"/>
            </Row>
            <Row label="Max Resolution">
              <Input value={form.maxRes||''} onChange={e=>set('maxRes', e.target.value)} placeholder="2160"/>
            </Row>
            <Row label="Min Size (GB)"><Input value={form.minSize||''} onChange={e=>set('minSize', e.target.value)} placeholder="0.5"/></Row>
            <Row label="Max Size (GB)"><Input value={form.maxSize||''} onChange={e=>set('maxSize', e.target.value)} placeholder="25"/></Row>
            <Row label="Min Seeders"><Input value={form.minSeeders||''} onChange={e=>set('minSeeders', e.target.value)} placeholder="10"/></Row>
            <Row label="Exclude Qualities (comma)"><Input value={form.excludedQualities||''} onChange={e=>set('excludedQualities', e.target.value)} placeholder="cam,camrip,..."/></Row>
            <Row label="Search Timeout (s)"><Input value={form.searchTimeout||''} onChange={e=>set('searchTimeout', e.target.value)} placeholder="60"/></Row>
          </Section>

          <Section title="SSL">
            <Row label="Enable SSL">
              <input type="checkbox" checked={!!form.SSL_ENABLED} onChange={e=>set('SSL_ENABLED', e.currentTarget.checked)} />
            </Row>
            <Row label="Host IP"><Input value={form.HOST_IP||''} onChange={e=>set('HOST_IP', e.target.value)} placeholder="192.168.x.x"/></Row>
          </Section>

          <Section title="Downloads / Seeding">
            <Row label="Enable Downloads">
              <input type="checkbox" checked={!!form.ENABLE_DOWNLOADS} onChange={e=>set('ENABLE_DOWNLOADS', e.currentTarget.checked)} />
            </Row>
            <Row label="Seed Ratio Limit"><Input value={form.SEED_RATIO_LIMIT||''} onChange={e=>set('SEED_RATIO_LIMIT', e.target.value)} placeholder="2.0"/></Row>
            <Row label="Idle Limit (minutes)"><Input value={form.SEED_IDLE_LIMIT_MINUTES||''} onChange={e=>set('SEED_IDLE_LIMIT_MINUTES', e.target.value)} placeholder="30"/></Row>
            <Row label="Auto-delete Completed">
              <input type="checkbox" checked={!!form.AUTO_DELETE_COMPLETED} onChange={e=>set('AUTO_DELETE_COMPLETED', e.currentTarget.checked)} />
            </Row>
            <Row label="Cleanup Interval (minutes)"><Input value={form.CLEANUP_INTERVAL_MINUTES||''} onChange={e=>set('CLEANUP_INTERVAL_MINUTES', e.target.value)} placeholder="10"/></Row>
            <Row label="Download Tags (comma)"><Input value={form.DOWNLOAD_TAGS||''} onChange={e=>set('DOWNLOAD_TAGS', e.target.value)} placeholder="private,internal"/></Row>
          </Section>

          <Section title="Transmission">
            <Row label="URL"><Input value={form.TRANSMISSION_URL||''} onChange={e=>set('TRANSMISSION_URL', e.target.value)} placeholder="http://transmission:9091/transmission/rpc"/></Row>
            <Row label="User"><Input value={form.TRANSMISSION_USER||''} onChange={e=>set('TRANSMISSION_USER', e.target.value)} /></Row>
            <Row label="Pass"><Input value={form.TRANSMISSION_PASS||''} onChange={e=>set('TRANSMISSION_PASS', e.target.value)} /></Row>
          </Section>

          <Section title="Trakt">
            <Row label="API Key"><Input value={form.traktApiKey||''} onChange={e=>set('traktApiKey', e.target.value)} /></Row>
          </Section>

          <Section title="Logging">
            <Row label="Log Level">
              <select value={form.logLevel||''} onChange={e=>set('logLevel', e.target.value)} style={{ padding: 8, background: '#0f172a', color: '#e2e8f0', border: '1px solid #1f2937', borderRadius: 4, width: '100%' }}>
                <option value="">Default (info)</option>
                <option value="debug">Debug</option>
                <option value="info">Info</option>
                <option value="warn">Warning</option>
                <option value="error">Error</option>
                <option value="fatal">Fatal</option>
              </select>
            </Row>
          </Section>

          <div style={{ display: 'flex', alignItems: 'center', gap: 12 }}>
            <button
              onClick={handleSaveClick}
              disabled={save.isLoading}
              style={{
                padding: '10px 20px',
                background: save.isLoading ? '#6b7280' : '#3b82f6',
                color: 'white',
                border: 'none',
                borderRadius: '6px',
                cursor: save.isLoading ? 'not-allowed' : 'pointer'
              }}
            >
              {save.isLoading ? 'Saving...' : 'Save Configuration'}
            </button>
            <button
              onClick={refreshConfig}
              disabled={cfg.isFetching}
              style={{
                padding: '10px 20px',
                background: cfg.isFetching ? '#6b7280' : '#10b981',
                color: 'white',
                border: 'none',
                borderRadius: '6px',
                cursor: cfg.isFetching ? 'not-allowed' : 'pointer'
              }}
            >
              {cfg.isFetching ? 'Refreshing...' : '🔄 Refresh'}
            </button>
            {toast && <span style={{ color: '#22c55e', fontWeight: 'bold' }}>{toast}</span>}
            {save.isError && <span style={{ color: '#ef4444', fontWeight: 'bold' }}>❌ Save failed</span>}
          </div>
          {errors.length > 0 && (
            <div style={{ marginTop: 8, color: '#ef4444' }}>
              <strong>Validation errors:</strong>
              <ul>
                {errors.map((e, i) => <li key={i}>{e}</li>)}
              </ul>
            </div>
          )}

          <Section title="Debug">
            <div style={{ fontSize: '12px', color: '#64748b', fontFamily: 'monospace' }}>
              Current config: {JSON.stringify(form, null, 2)}
            </div>
          </Section>

          <Section title="Install Addon">
            {!form.SSL_ENABLED && (
              <div style={{ color: '#fbbf24', padding: 10 }}>
                HTTPS required. Enable SSL and open {httpsOrigin} to install the addon.
              </div>
            )}
            <div style={{ padding: 10 }}>
              <button onClick={() => { window.location.href = stremioLink }}>Install in Stremio</button>
            </div>
          </Section>
        </div>
      )}
    </div>
  )
}

function Section({ title, children }: any) {
  return (
    <div style={{ border: '1px solid #1f2937', borderRadius: 6 }}>
      <div style={{ padding: 10, borderBottom: '1px solid #1f2937', fontWeight: 600 }}>{title}</div>
      <div style={{ padding: 10, display: 'grid', gap: 10 }}>{children}</div>
    </div>
  )
}

function Row({ label, children }: any) {
  return (
    <label style={{ display: 'grid', gridTemplateColumns: '220px 1fr', alignItems: 'center', gap: 12 }}>
      <div style={{ color: '#94a3b8' }}>{label}</div>
      {children}
    </label>
  )
}

function Input(props: any) {
  return <input {...props} style={{ padding: 8, background: '#0f172a', color: '#e2e8f0', border: '1px solid #1f2937', borderRadius: 4, width: '100%' }} />
}


