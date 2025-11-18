import React from 'react'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import api from '../services/api'
import ConfirmationDialog from '../components/ConfirmationDialog'

export default function SettingsTab() {
  const qc = useQueryClient()
  const cfg = useQuery({
    queryKey: ['config-yaml'],
    queryFn: async () => {
      const res = await api.get('/api/v1/config/yaml')
      return (res.data && res.data.data) ? res.data.data : (res.data || {})
    },
    staleTime: 60000, // Cache config for 1 minute (config doesn't change often)
    gcTime: 5 * 60 * 1000, // Keep in cache for 5 minutes
  })

  const [form, setForm] = React.useState<any>({})
  const [lastSaved, setLastSaved] = React.useState<any>(null)
  const [errors, setErrors] = React.useState<string[]>([])
  const [toast, setToast] = React.useState<string | null>(null)
  const [activeTab, setActiveTab] = React.useState<'settings' | 'docs'>('settings')
  const [pruneDialogOpen, setPruneDialogOpen] = React.useState(false)
  const [pruneWorking, setPruneWorking] = React.useState(false)
  const [precacheDialogOpen, setPrecacheDialogOpen] = React.useState(false)
  const [precacheWorking, setPrecacheWorking] = React.useState(false)
  const [showTraktApiKey, setShowTraktApiKey] = React.useState(false)
  const [showTmdbApiKey, setShowTmdbApiKey] = React.useState(false)
  const [showOmdbApiKey, setShowOmdbApiKey] = React.useState(false)

  React.useEffect(() => {
    qc.invalidateQueries({ queryKey: ['config-yaml'] })
    qc.refetchQueries({ queryKey: ['config-yaml'] })
  }, [qc])

  const refreshConfig = () => {
    qc.invalidateQueries({ queryKey: ['config-yaml'] })
    qc.refetchQueries({ queryKey: ['config-yaml'] })
  }

  function flattenConfig(d: any) {
    if (!d || typeof d !== 'object') return {}
    const flat: any = {}
    
    // Prowlarr configuration
    if (d.prowlarr && typeof d.prowlarr === 'object') {
      flat.pUrl = d.prowlarr.url ?? ''
      flat.pKey = d.prowlarr.apiKey ?? ''
      flat.pTags = Array.isArray(d.prowlarr.tags) ? d.prowlarr.tags.join(',') : (d.prowlarr.tags ?? '')
    }
    
    // Trakt configuration
    if (d.trakt && typeof d.trakt === 'object') {
      flat.traktApiKey = d.trakt.apiKey ?? ''
    }
    
    // TMDB configuration
    if (d.tmdb && typeof d.tmdb === 'object') {
      flat.tmdbApiKey = d.tmdb.apiKey ?? ''
    }
    
    // OMDB configuration
    if (d.omdb && typeof d.omdb === 'object') {
      flat.omdbApiKey = d.omdb.apiKey ?? ''
    }
    
    // SSL configuration
    if (d.ssl && typeof d.ssl === 'object') {
      flat.SSL_ENABLED = d.ssl.enabled ?? false
      flat.HOST_IP = d.ssl.host_ip ?? ''
    }
    
    // Downloads configuration
    if (d.downloads && typeof d.downloads === 'object') {
      flat.AUTO_DELETE_COMPLETED = d.downloads.autoDeleteCompleted ?? false
      flat.CLEANUP_INTERVAL_MINUTES = d.downloads.cleanupIntervalMinutes ?? ''
    }
    
    // Transmission configuration
    if (d.transmission && typeof d.transmission === 'object') {
      flat.TRANSMISSION_URL = d.transmission.url ?? ''
      flat.TRANSMISSION_USER = d.transmission.username ?? ''
      flat.TRANSMISSION_PASS = d.transmission.password ?? ''
      flat.SEED_RATIO_LIMIT = d.transmission.seedRatioLimit ?? ''
      flat.SEED_IDLE_LIMIT_MINUTES = d.transmission.idleSeedingLimitMinutes ?? ''
    }
    
    // Search configuration
    if (d.search && typeof d.search === 'object') {
      flat.minRes = d.search.minResolution ?? ''
      flat.maxRes = d.search.maxResolution ?? ''
      flat.minSize = d.search.minSize ?? ''
      flat.maxSize = d.search.maxSize ?? ''
      flat.minSeeders = d.search.minSeeders ?? ''
      flat.excludedQualities = d.search.excludedQualities ?? ''
      flat.searchTimeout = d.search.searchTimeout ?? ''
      flat.pruneTopN = d.search.pruneTopN ?? ''
      flat.minScore = d.search.minScore ?? ''
      flat.forcedDiscoverySeasons = d.search.forcedDiscoverySeasons ?? ''
    }
    
    // Cache configuration
    if (d.cache && typeof d.cache === 'object') {
      flat.sortMethod = d.cache.sortMethod ?? ''
    }
    
    // Log level
    flat.logLevel = d.logLevel ?? 'info'
    
    return flat
  }

  function unflattenConfig(flat: any) {
    const nested: any = {}
    
    // Prowlarr configuration
    if (flat.pUrl || flat.pKey || flat.pTags) {
      nested.prowlarr = {
        url: flat.pUrl || '',
        apiKey: flat.pKey || '',
        tags: flat.pTags || ''
      }
    }
    
    // Trakt configuration
    if (flat.traktApiKey) {
      nested.trakt = {
        apiKey: flat.traktApiKey
      }
    }
    
    // TMDB configuration
    if (flat.tmdbApiKey) {
      nested.tmdb = {
        apiKey: flat.tmdbApiKey
      }
    }
    
    // OMDB configuration
    if (flat.omdbApiKey) {
      nested.omdb = {
        apiKey: flat.omdbApiKey
      }
    }
    
    // SSL configuration
    if (flat.SSL_ENABLED !== undefined || flat.HOST_IP) {
      nested.ssl = {
        enabled: flat.SSL_ENABLED || false,
        host_ip: flat.HOST_IP || ''
      }
    }
    
    // Downloads configuration
    if (flat.AUTO_DELETE_COMPLETED !== undefined || flat.CLEANUP_INTERVAL_MINUTES) {
      nested.downloads = {
        autoDeleteCompleted: flat.AUTO_DELETE_COMPLETED || false,
        cleanupIntervalMinutes: flat.CLEANUP_INTERVAL_MINUTES || 10
      }
    }
    
    // Transmission configuration
    if (flat.TRANSMISSION_URL || flat.TRANSMISSION_USER || flat.TRANSMISSION_PASS || flat.SEED_RATIO_LIMIT || flat.SEED_IDLE_LIMIT_MINUTES) {
      nested.transmission = {
        url: flat.TRANSMISSION_URL || '',
        username: flat.TRANSMISSION_USER || '',
        password: flat.TRANSMISSION_PASS || '',
        seedRatioLimit: flat.SEED_RATIO_LIMIT || '',
        idleSeedingLimitMinutes: flat.SEED_IDLE_LIMIT_MINUTES || ''
      }
    }
    
    // Search configuration
    if (flat.minRes || flat.maxRes || flat.minSize || flat.maxSize || flat.minSeeders || flat.excludedQualities || flat.searchTimeout || flat.pruneTopN || flat.minScore || flat.forcedDiscoverySeasons) {
      nested.search = {
        minResolution: flat.minRes || '',
        maxResolution: flat.maxRes || '',
        minSize: flat.minSize || '',
        maxSize: flat.maxSize || '',
        minSeeders: flat.minSeeders || '',
        excludedQualities: flat.excludedQualities || '',
        searchTimeout: flat.searchTimeout || ''
      }
      if (flat.pruneTopN) nested.search.pruneTopN = flat.pruneTopN
      if (flat.minScore) nested.search.minScore = flat.minScore
      if (flat.forcedDiscoverySeasons) nested.search.forcedDiscoverySeasons = flat.forcedDiscoverySeasons
    }
    
    // Cache configuration
    if (flat.sortMethod) {
      nested.cache = {
        sortMethod: flat.sortMethod
      }
    }
    
    // Log level
    if (flat.logLevel) {
      nested.logLevel = flat.logLevel
    }
    
    return nested
  }

  React.useEffect(() => {
    if (!cfg.data) return
    let d = cfg.data

    if (typeof d === 'string') {
      try { d = JSON.parse(d) } catch { console.error('Failed to parse config string from server'); return }
    }
    if (!d || typeof d !== 'object') return
    const flat = flattenConfig(d)
    const hasImportantFields = flat.pUrl || flat.SSL_ENABLED !== undefined || flat.logLevel
    
    if (lastSaved && (Object.keys(flat).length === 0 || !hasImportantFields)) {
      setForm(lastSaved)
    } else {
      setForm(flat)
    }
  }, [cfg.data, lastSaved])

  const restartKeys = React.useMemo(() => [
    'TRANSMISSION_URL',
    'TRANSMISSION_USER',
    'TRANSMISSION_PASS',
    'SSL_ENABLED',
    'HOST_IP',
    'pUrl'
  ], [])

  const originalFlat = React.useMemo(() => {
    if (!cfg.data) return {}
    let d = cfg.data
    if (typeof d === 'string') {
      try { d = JSON.parse(d) } catch { d = {} }
    }
    return flattenConfig(d)
  }, [cfg.data])

  const restartRequired = React.useMemo(() => {
    for (const k of restartKeys) {
      const a = originalFlat[k]
      const b = form[k]
      if (String(a || '') !== String(b || '')) return true
    }
    return false
  }, [originalFlat, form, restartKeys])

  const save = useMutation({
    mutationFn: async (body: any) => {
      const res = await api.post('/api/v1/config/yaml', body)
      return res.data
    },
    onSuccess: (data: any) => {
      const serverData = data && (data.data || data)
      if (serverData && typeof serverData === 'object') {
        const newFlat = flattenConfig(serverData)
        setForm(newFlat)
        setLastSaved(newFlat)
        setToast('Saved and applied')
        qc.invalidateQueries()
        qc.refetchQueries()
      } else {
        setToast('Saved')
      }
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
        if (parts.length !== 4 || parts.some((p: string) => isNaN(Number(p)) || Number(p) < 0 || Number(p) > 255)) {
          errs.push('HOST_IP must be a valid IPv4 address')
        }
      }
    }

    // Numeric validations
    const numFields: Array<[string,string,number?,number?]> = [
      ['minSize','Min Size (GB)',0,1000],
      ['maxSize','Max Size (GB)',0,10000],
      ['minSeeders','Min Seeders',0,100000],
      ['searchTimeout','Search Timeout (s)',1,600],
      ['pruneTopN','Prune Top N',1,100],
      ['minScore','Min Score',0,1000],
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
    const nestedConfig = unflattenConfig(form)
    save.mutate(nestedConfig)
  }

  const set = (k: string, v: any) => setForm((prev: any) => ({ ...prev, [k]: v }))

  const triggerPrune = () => {
    setPruneDialogOpen(true)
  }

  const confirmPrune = React.useCallback(async () => {
    setPruneDialogOpen(false)
    setPruneWorking(true)
    try {
      await api.post('/cache/prune-apply')
      setToast('Full DB prune triggered (runs in background).')
    } catch (error) {
      setToast('Failed to trigger database prune. Please try again.')
    } finally {
      setPruneWorking(false)
    }
  }, [])

  const triggerForcePrecache = () => {
    setPrecacheDialogOpen(true)
  }

  const confirmForcePrecache = React.useCallback(async () => {
    setPrecacheDialogOpen(false)
    setPrecacheWorking(true)
    try {
      await api.post('/cache/precache')
      setToast('Force precache triggered (runs in background).')
    } catch (error) {
      setToast('Failed to trigger force precache. Please try again.')
    } finally {
      setPrecacheWorking(false)
    }
  }, [])

  const buildUserData = () => {
    const ud: any = {}
    const keys = ['pUrl','pKey','pTags','minRes','maxRes','minSize','maxSize','minSeeders','excludedQualities','searchTimeout','sortMethod','tmdbApiKey','omdbApiKey']
    keys.forEach(k => { if (form[k] !== undefined && form[k] !== '') ud[k] = form[k] })
    return ud
  }

  const sslDomain = React.useMemo(() => {
    if (form.SSL_ENABLED && form.HOST_IP) {
      try { return `${String(form.HOST_IP).split('.').join('-')}.my.local-ip.co` } catch { /* ignore */ }
    }
    return window.location.host
  }, [form.SSL_ENABLED, form.HOST_IP])

  // const manifestURL = React.useMemo(() => {
  //   const ud = buildUserData()
  //   const encoded = encodeURIComponent(JSON.stringify(ud))
  //   return `https://${sslDomain}/${encoded}/manifest.json`
  // }, [form, sslDomain])

  // const baseManifestURL = React.useMemo(() => `https://${sslDomain}/manifest.json`, [sslDomain])
  const stremioLink = React.useMemo(() => `stremio://${sslDomain}/${encodeURIComponent(JSON.stringify(buildUserData()))}/manifest.json`, [form, sslDomain])
  const httpsOrigin = React.useMemo(() => `https://${sslDomain}`, [sslDomain])

  return (
    <div className="settings-tab">
      <div className="tab-header">
        <h2>Settings</h2>
        <p>Configure your StreamX instance</p>
        <div className="tab-nav">
          <button 
            className={activeTab === 'settings' ? 'active' : ''} 
            onClick={() => setActiveTab('settings')}
          >
            Configuration
          </button>
          <button 
            className={activeTab === 'docs' ? 'active' : ''} 
            onClick={() => setActiveTab('docs')}
          >
            API Documentation
          </button>
        </div>
      </div>

      {cfg.isLoading ? (
        <div className="loading-state">
          <div className="loading-spinner"></div>
          <p>Loading configuration...</p>
        </div>
      ) : (
        <>
          {activeTab === 'settings' && (
            <div className="settings-content">
              <div className="settings-grid">
            <SettingsSection title="Prowlarr">
              <SettingsRow label="URL">
                <Input value={form.pUrl||''} onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('pUrl', e.target.value)} placeholder="http://prowlarr:9696"/>
              </SettingsRow>
              <SettingsRow label="API Key">
                <Input value={form.pKey||''} onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('pKey', e.target.value)} />
              </SettingsRow>
              <SettingsRow label="Tags (comma)">
                <Input value={form.pTags||''} onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('pTags', e.target.value)} />
              </SettingsRow>
            </SettingsSection>

            <SettingsSection title="Filtering">
              <SettingsRow label="Min Resolution">
                <Input value={form.minRes||''} onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('minRes', e.target.value)} placeholder="720"/>
              </SettingsRow>
              <SettingsRow label="Max Resolution">
                <Input value={form.maxRes||''} onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('maxRes', e.target.value)} placeholder="2160"/>
              </SettingsRow>
              <SettingsRow label="Min Size (GB)">
                <Input value={form.minSize||''} onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('minSize', e.target.value)} placeholder="0.5"/>
              </SettingsRow>
              <SettingsRow label="Max Size (GB)">
                <Input value={form.maxSize||''} onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('maxSize', e.target.value)} placeholder="25"/>
              </SettingsRow>
              <SettingsRow label="Min Seeders (global)">
                <div>
                  <Input value={form.minSeeders||''} onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('minSeeders', e.target.value)} placeholder="10"/>
                  <div className="field-help">
                    Global-only: applies to pruning and request-time filtering. Per-entry overrides are ignored.
                  </div>
                </div>
              </SettingsRow>
              <SettingsRow label="Exclude Qualities (comma)">
                <Input value={form.excludedQualities||''} onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('excludedQualities', e.target.value)} placeholder="cam,camrip,..."/>
              </SettingsRow>
              <SettingsRow label="Search Timeout (s)">
                <Input value={form.searchTimeout||''} onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('searchTimeout', e.target.value)} placeholder="60"/>
              </SettingsRow>
              <SettingsRow label="Prune Top N">
                <Input value={form.pruneTopN||''} onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('pruneTopN', e.target.value)} placeholder="5"/>
              </SettingsRow>
              <SettingsRow label="Min Score">
                <Input value={form.minScore||''} onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('minScore', e.target.value)} placeholder="30"/>
              </SettingsRow>
              <SettingsRow label="Forced discovery seasons">
                <Input value={form.forcedDiscoverySeasons||''} onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('forcedDiscoverySeasons', e.target.value)} placeholder="3"/>
              </SettingsRow>
            </SettingsSection>

            <SettingsSection title="Cache & Sorting">
              <SettingsRow label="Sort Method">
                <select value={form.sortMethod||'quality'} onChange={(e: React.ChangeEvent<HTMLSelectElement>)=>set('sortMethod', e.target.value)} className="select-input">
                  <option value="quality">Quality Score (Recommended)</option>
                  <option value="size">File Size (Largest First)</option>
                  <option value="seeders">Seeders (Most First)</option>
                  <option value="resolution">Resolution (Highest First)</option>
                  <option value="date">Upload Date (Newest First)</option>
                </select>
                <div className="field-help">
                  How torrents are sorted when multiple options are available. Quality Score uses a sophisticated algorithm balancing quality, size, and availability.
                </div>
              </SettingsRow>
            </SettingsSection>

            <SettingsSection title="SSL">
              <SettingsRow label="Enable SSL">
                <input type="checkbox" checked={!!form.SSL_ENABLED} onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('SSL_ENABLED', e.currentTarget.checked)} />
              </SettingsRow>
              <SettingsRow label="Host IP">
                <Input value={form.HOST_IP||''} onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('HOST_IP', e.target.value)} placeholder="192.168.x.x"/>
              </SettingsRow>
            </SettingsSection>

            <SettingsSection title="Downloads / Seeding">
              <SettingsRow label="Seed Ratio Limit">
                <Input value={form.SEED_RATIO_LIMIT||''} onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('SEED_RATIO_LIMIT', e.target.value)} placeholder="2.0"/>
              </SettingsRow>
              <SettingsRow label="Idle Limit (minutes)">
                <Input value={form.SEED_IDLE_LIMIT_MINUTES||''} onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('SEED_IDLE_LIMIT_MINUTES', e.target.value)} placeholder="30"/>
              </SettingsRow>
              <SettingsRow label="Auto-delete Completed">
                <input type="checkbox" checked={!!form.AUTO_DELETE_COMPLETED} onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('AUTO_DELETE_COMPLETED', e.currentTarget.checked)} />
              </SettingsRow>
              <SettingsRow label="Cleanup Interval (minutes)">
                <Input value={form.CLEANUP_INTERVAL_MINUTES||''} onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('CLEANUP_INTERVAL_MINUTES', e.target.value)} placeholder="10"/>
              </SettingsRow>
            </SettingsSection>

            <SettingsSection title="Transmission">
              <SettingsRow label="URL">
                <Input value={form.TRANSMISSION_URL||''} onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('TRANSMISSION_URL', e.target.value)} placeholder="http://transmission:9091/transmission/rpc"/>
              </SettingsRow>
              <SettingsRow label="User">
                <Input value={form.TRANSMISSION_USER||''} onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('TRANSMISSION_USER', e.target.value)} />
              </SettingsRow>
              <SettingsRow label="Pass">
                <Input value={form.TRANSMISSION_PASS||''} onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('TRANSMISSION_PASS', e.target.value)} />
              </SettingsRow>
            </SettingsSection>

            <SettingsSection title="Trakt">
              <SettingsRow label="API Key">
                <div className="secret-input">
                  <Input
                    type={showTraktApiKey ? 'text' : 'password'}
                    value={form.traktApiKey || ''}
                    onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('traktApiKey', e.target.value)}
                  />
                  <button
                    type="button"
                    className="toggle-visibility"
                    onClick={() => setShowTraktApiKey((prev) => !prev)}
                  >
                    {showTraktApiKey ? 'Hide' : 'Show'}
                  </button>
                </div>
              </SettingsRow>
            </SettingsSection>

            <SettingsSection title="TMDB">
              <SettingsRow label="API Key">
                <div className="secret-input">
                  <Input
                    type={showTmdbApiKey ? 'text' : 'password'}
                    value={form.tmdbApiKey || ''}
                    onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('tmdbApiKey', e.target.value)}
                    placeholder="Your TMDB API key for movie/show images"
                  />
                  <button
                    type="button"
                    className="toggle-visibility"
                    onClick={() => setShowTmdbApiKey((prev) => !prev)}
                  >
                    {showTmdbApiKey ? 'Hide' : 'Show'}
                  </button>
                </div>
              </SettingsRow>
            </SettingsSection>

            <SettingsSection title="OMDB">
              <SettingsRow label="API Key">
                <div className="secret-input">
                  <Input
                    type={showOmdbApiKey ? 'text' : 'password'}
                    value={form.omdbApiKey || ''}
                    onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('omdbApiKey', e.target.value)}
                    placeholder="Your OMDB API key for IMDB ratings (optional)"
                  />
                  <button
                    type="button"
                    className="toggle-visibility"
                    onClick={() => setShowOmdbApiKey((prev) => !prev)}
                  >
                    {showOmdbApiKey ? 'Hide' : 'Show'}
                  </button>
                </div>
                <div style={{ fontSize: '0.85rem', color: '#666', marginTop: '0.25rem' }}>
                  Get a free API key from <a href="http://www.omdbapi.com/apikey.aspx" target="_blank" rel="noopener noreferrer">omdbapi.com</a>
                </div>
              </SettingsRow>
            </SettingsSection>

            <SettingsSection title="Logging">
              <SettingsRow label="Log Level">
                <select value={form.logLevel || 'info'} onChange={(e: React.ChangeEvent<HTMLSelectElement>)=>set('logLevel', e.target.value)} className="select-input">
                  <option value="debug">Debug</option>
                  <option value="info">Info</option>
                  <option value="warn">Warning</option>
                  <option value="error">Error</option>
                </select>
              </SettingsRow>
            </SettingsSection>

            <SettingsSection title="Database Maintenance">
              <SettingsRow label="Full DB Prune">
                <div>
                  <button
                    onClick={triggerPrune}
                    disabled={pruneWorking}
                    className="btn btn-danger"
                  >
                    {pruneWorking ? 'Pruning…' : 'Run Full Prune'}
                  </button>
                  <div className="field-help">
                    Removes surplus torrents per entry according to prune rules (runs in background).
                  </div>
                </div>
              </SettingsRow>
              <SettingsRow label="Force Precache">
                <div>
                  <button
                    onClick={triggerForcePrecache}
                    disabled={precacheWorking}
                    className="btn btn-warning"
                  >
                    {precacheWorking ? 'Pre-caching…' : 'Force Precache Now'}
                  </button>
                  <div className="field-help">
                    Immediately queues the manual precache job to refresh popular content.
                  </div>
                </div>
              </SettingsRow>
            </SettingsSection>

            <SettingsSection title="Finalize & Install">
              <div className="settings-actions-layout">
                <div className="settings-actions-group">
                  <div className="finalize-card finalize-config-card">
                    <div className="finalize-card-header">
                      <div className="finalize-title">Configuration Actions</div>
                      <div className="finalize-subtitle">Save updates or refresh the current config.</div>
                    </div>
                    <div className="settings-actions-buttons">
                      <button
                        onClick={handleSaveClick}
                        disabled={save.isPending}
                        className="btn btn-primary"
                      >
                        {save.isPending ? 'Saving...' : 'Save Configuration'}
                      </button>
                      <button
                        onClick={refreshConfig}
                        disabled={cfg.isFetching}
                        className="btn btn-secondary"
                      >
                        {cfg.isFetching ? 'Refreshing...' : 'Refresh'}
                      </button>
                    </div>
                    {restartRequired && (
                      <div className="restart-warning">
                        Warning: some changes require a container restart to fully take effect.
                      </div>
                    )}
                    {(toast || save.isError) && (
                      <div className="settings-action-messages">
                        {toast && <span className="success-message">{toast}</span>}
                        {save.isError && <span className="error-message">Save failed</span>}
                      </div>
                    )}
                    {errors.length > 0 && (
                      <div className="validation-errors">
                        <strong>Validation errors:</strong>
                        <ul>
                          {errors.map((e, i) => <li key={i}>{e}</li>)}
                        </ul>
                      </div>
                    )}
                  </div>
                </div>
                <div className="settings-actions-group addon-group">
                  <div className="finalize-card finalize-addon-card">
                    {!form.SSL_ENABLED && (
                      <div className="ssl-warning">
                        HTTPS required. Enable SSL and open {httpsOrigin} to install the addon.
                      </div>
                    )}
                    <div className="addon-install-content">
                      <div className="addon-install-title">Install StreamX in Stremio</div>
                      <div className="addon-install-note">Launch Stremio with this addon ready to use.</div>
                    </div>
                    <div className="install-actions">
                      <button onClick={() => { window.location.href = stremioLink }} className="btn btn-success">
                        Install in Stremio
                      </button>
                    </div>
                  </div>
                </div>
              </div>
            </SettingsSection>
          </div>
            </div>
          )}
          
          {activeTab === 'docs' && (
            <div className="docs-content">
              <DocsPage />
            </div>
          )}
        </>
      )}
      <ConfirmationDialog
        isOpen={pruneDialogOpen}
        title="Run Full Database Prune"
        message="This will prune cached torrents, keeping only the top entries per item. The job runs in the background and cannot be undone. Continue?"
        onConfirm={confirmPrune}
        onCancel={() => setPruneDialogOpen(false)}
      />
      <ConfirmationDialog
        isOpen={precacheDialogOpen}
        title="Force Manual Precache"
        message="This triggers the manual precache routine immediately. It runs in the background and may take several minutes. Continue?"
        onConfirm={confirmForcePrecache}
        onCancel={() => setPrecacheDialogOpen(false)}
      />
    </div>
  )
}

function SettingsSection({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <div className="settings-section">
      <div className="section-header">{title}</div>
      <div className="section-content">{children}</div>
    </div>
  )
}

function SettingsRow({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="settings-row">
      <label className="row-label">{label}</label>
      <div className="row-content">{children}</div>
    </div>
  )
}

function Input(props: any) {
  return <input {...props} className="settings-input" />
}

function DocsPage() {
  const apiEndpoints = [
    {
      category: "Trakt API",
      endpoints: [
        { method: "GET", path: "/trakt/trending", description: "Get trending movies/shows", params: "?type=movies&limit=20" },
        { method: "GET", path: "/trakt/popular", description: "Get popular movies/shows", params: "?type=movies&limit=20" },
        { method: "GET", path: "/trakt/anticipated", description: "Get anticipated movies/shows", params: "?type=movies&limit=20" },
        { method: "GET", path: "/trakt/search", description: "Search movies/shows", params: "?q=query&type=movie&limit=25&strict=false" },
        { method: "GET", path: "/trakt/debug", description: "Debug Trakt configuration" }
      ]
    },
    {
      category: "TMDB API",
      endpoints: [
        { method: "GET", path: "/api/tmdb/images/:tmdbId", description: "Get TMDB images for movie/show (cached)", params: "?type=movie" },
        { method: "DELETE", path: "/api/tmdb/images/cache", description: "Clear TMDB images cache", params: "?tmdb_id=123&type=movie (optional)" }
      ]
    },
    {
      category: "Cache Management",
      endpoints: [
        { method: "GET", path: "/api/cache/stats", description: "Get cache statistics" },
        { method: "GET", path: "/api/cache/content", description: "Get cached content", params: "?page=1&limit=20&type=movie&search=query" },
        { method: "GET", path: "/api/cache/content/:cacheKey", description: "Get specific cached item details" },
        { method: "DELETE", path: "/api/cache/content/:cacheKey", description: "Delete cached content" },
        { method: "DELETE", path: "/api/cache/clear", description: "Clear all cache" },
        { method: "POST", path: "/cache-refresh", description: "Refresh cache", params: "?type=trakt" },
        { method: "POST", path: "/api/cache/cleanup-duplicates", description: "Cleanup duplicate cache entries" },
        { method: "POST", path: "/api/cache/cleanup-ambiguous-series", description: "Cleanup ambiguous series entries" },
        { method: "POST", path: "/api/cache/fix-corrupted-imdb-ids", description: "Fix corrupted IMDB IDs (with colons)" },
        { method: "POST", path: "/api/cache/fix-malformed-imdb-ids", description: "Fix malformed IMDB IDs (wrong format)" },
        { method: "POST", path: "/api/cache/fix-all-issues", description: "Fix all cache issues (comprehensive cleanup)" },
        { method: "POST", path: "/api/cache/force-precache-refresh", description: "Force refresh all precached content" },
        { method: "POST", path: "/api/cache/force-refresh-movies", description: "Force refresh movies only" },
        { method: "POST", path: "/api/cache/force-refresh-shows", description: "Force refresh shows only" }
      ]
    },
    {
      category: "Configuration",
      endpoints: [
        { method: "GET", path: "/api/v1/config/yaml", description: "Get YAML configuration" },
        { method: "POST", path: "/api/v1/config/yaml", description: "Save YAML configuration" },
        { method: "GET", path: "/api/v1/config/validate", description: "Validate configuration file" },
        { method: "POST", path: "/config/reload", description: "Reload configuration" },
        { method: "GET", path: "/debug/config", description: "Debug configuration" }
      ]
    },
    {
      category: "System",
      endpoints: [
        { method: "GET", path: "/api/v1/system/health", description: "Health check" },
        { method: "GET", path: "/api/v1/system/info", description: "System information" },
        { method: "GET", path: "/debug/certs", description: "SSL certificate status" },
        { method: "POST", path: "/api/v1/certs/refresh", description: "Refresh SSL certificates" }
      ]
    },
    {
      category: "Logging",
      endpoints: [
        { method: "GET", path: "/api/logging/level", description: "Get log level" },
        { method: "POST", path: "/api/logging/level", description: "Set log level", params: "?level=debug" },
        { method: "GET", path: "/api/v1/logs", description: "Get logs", params: "?limit=100" },
        { method: "DELETE", path: "/api/v1/logs", description: "Clear logs" }
      ]
    },
    {
      category: "Stremio Addon",
      endpoints: [
        { method: "GET", path: "/manifest.json", description: "Addon manifest" },
        { method: "GET", path: "/:userData/manifest.json", description: "User-specific manifest" },
        { method: "GET", path: "/stream/:type/:id.json", description: "Get streams for content" },
        { method: "GET", path: "/:userData/stream/:type/:id.json", description: "User-specific streams" },
        { method: "GET", path: "/logo", description: "Addon logo" }
      ]
    }
  ]

  return (
    <div className="docs-page">
      <div className="docs-header">
        <h3>StreamX API Documentation</h3>
        <p>Complete reference for all available API endpoints</p>
      </div>
      
      <div className="docs-sections">
        {apiEndpoints.map((section, index) => (
          <div key={index} className="docs-section">
            <h4>{section.category}</h4>
            <div className="endpoints-list">
              {section.endpoints.map((endpoint, idx) => (
                <div key={idx} className="endpoint-item">
                  <div className="endpoint-header">
                    <span className={`method method-${endpoint.method.toLowerCase()}`}>
                      {endpoint.method}
                    </span>
                    <code className="endpoint-path">{endpoint.path}</code>
                    {endpoint.params && (
                      <code className="endpoint-params">{endpoint.params}</code>
                    )}
                  </div>
                  <p className="endpoint-description">{endpoint.description}</p>
                </div>
              ))}
            </div>
          </div>
        ))}
      </div>
      
    </div>
  )
}
