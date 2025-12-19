import React from 'react'
import { useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import api from '../services/api'
import ConfirmationDialog from '../components/ConfirmationDialog'
import StatsTab from './StatsTab'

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
  const [pruneDialogOpen, setPruneDialogOpen] = React.useState(false)
  const [pruneWorking, setPruneWorking] = React.useState(false)
  const [precacheDialogOpen, setPrecacheDialogOpen] = React.useState(false)
  const [precacheWorking, setPrecacheWorking] = React.useState(false)
  const [refreshPrecacheDialogOpen, setRefreshPrecacheDialogOpen] = React.useState(false)
  const [refreshPrecacheWorking, setRefreshPrecacheWorking] = React.useState(false)
  const [showTraktApiKey, setShowTraktApiKey] = React.useState(false)
  const [showTmdbApiKey, setShowTmdbApiKey] = React.useState(false)
  const [showProwlarrApiKey, setShowProwlarrApiKey] = React.useState(false)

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
    }
    
    // Trakt configuration
    if (d.trakt && typeof d.trakt === 'object') {
      flat.traktApiKey = d.trakt.apiKey ?? ''
    }
    
    // TMDB configuration
    if (d.tmdb && typeof d.tmdb === 'object') {
      flat.tmdbApiKey = d.tmdb.apiKey ?? ''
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
      flat.preferredResolution = d.cache.preferredResolution ?? ''
    }
    
    // Log level
    flat.logLevel = d.logLevel ?? 'info'
    
    return flat
  }

  function unflattenConfig(flat: any) {
    const nested: any = {}
    
    // Prowlarr configuration
    if (flat.pUrl || flat.pKey) {
      nested.prowlarr = {
        url: flat.pUrl || '',
        apiKey: flat.pKey || ''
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
    if (flat.sortMethod || flat.preferredResolution) {
      nested.cache = {}
      if (flat.sortMethod) nested.cache.sortMethod = flat.sortMethod
      if (flat.preferredResolution) nested.cache.preferredResolution = flat.preferredResolution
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
      try { d = JSON.parse(d) } catch { return }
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
      setToast(`Failed to save configuration: ${error.response?.data?.error || error.message || 'Unknown error'}`)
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

  const triggerRefreshPrecache = () => {
    setRefreshPrecacheDialogOpen(true)
  }

  const confirmRefreshPrecache = React.useCallback(async () => {
    setRefreshPrecacheDialogOpen(false)
    setRefreshPrecacheWorking(true)
    try {
      // Trigger full discovery precache for all categories/types
      await api.post('/api/precache/all')
      setToast('Full discovery metadata precache triggered (runs in background).')
    } catch (error) {
      setToast('Failed to trigger discovery precache. Please try again.')
    } finally {
      setRefreshPrecacheWorking(false)
    }
  }, [])

  const buildUserData = () => {
    const ud: any = {}
    const keys = ['pUrl','pKey','minRes','maxRes','minSize','maxSize','minSeeders','excludedQualities','searchTimeout','sortMethod','preferredResolution','tmdbApiKey']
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
      {cfg.isLoading ? (
        <div className="loading-state">
          <div className="loading-spinner"></div>
          <p>Loading configuration...</p>
        </div>
      ) : (
            <div className="settings-content">
              <div className="settings-layout">
                <div className="settings-left">
                  <div className="settings-grid-header">
                    <h2>Settings</h2>
                  </div>
                  <div className="settings-grid">
            <SettingsSection title="Prowlarr">
              <SettingsRow label="URL">
                <Input value={form.pUrl||''} onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('pUrl', e.target.value)} placeholder="http://prowlarr:9696"/>
              </SettingsRow>
              <SettingsRow label="API Key">
                <div className="secret-input">
                  <Input
                    type={showProwlarrApiKey ? 'text' : 'password'}
                    value={form.pKey || ''}
                    onChange={(e: React.ChangeEvent<HTMLInputElement>)=>set('pKey', e.target.value)}
                  />
                  <button
                    type="button"
                    className="toggle-visibility"
                    onClick={() => setShowProwlarrApiKey((prev) => !prev)}
                  >
                    {showProwlarrApiKey ? 'Hide' : 'Show'}
                  </button>
                </div>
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
              <SettingsRow label="Preferred Resolution">
                <select value={form.preferredResolution||'1080'} onChange={(e: React.ChangeEvent<HTMLSelectElement>)=>set('preferredResolution', e.target.value)} className="select-input">
                  <option value="480">480p</option>
                  <option value="720">720p</option>
                  <option value="1080">1080p (Default)</option>
                  <option value="2160">4K (2160p)</option>
                </select>
                <div className="field-help">
                  Preferred resolution gets bonus points in quality scoring. Torrents matching this resolution will be prioritized when sorting by quality.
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
                    Comprehensive database cleanup: fixes corrupted IMDB IDs, removes ambiguous entries, keeps only top-quality torrents per item, and cleans up unrelated torrents. Runs in background and cannot be undone.
                  </div>
                </div>
              </SettingsRow>
              <SettingsRow label="Force Torrent Precache">
                <div>
                  <button
                    onClick={triggerForcePrecache}
                    disabled={precacheWorking}
                    className="btn btn-warning"
                  >
                    {precacheWorking ? 'Pre-caching…' : 'Force Torrent Precache'}
                  </button>
                  <div className="field-help">
                    Immediately queues the manual precache job to refresh popular content and cache torrent search results.
                  </div>
                </div>
              </SettingsRow>
              <SettingsRow label="Refresh Discovery Metadata">
                <div>
                  <button
                    onClick={triggerRefreshPrecache}
                    disabled={refreshPrecacheWorking}
                    className="btn btn-info"
                  >
                    {refreshPrecacheWorking ? 'Refreshing…' : 'Refresh Discovery Metadata'}
                  </button>
                  <div className="field-help">
                    Refreshes UI discovery metadata (languages, genres, ratings) for existing entries. Does not cache torrents.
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
                <div className="settings-right">
                  <div className="settings-grid-header">
                    <h2>Database Analytics</h2>
                  </div>
                  <StatsTab hideHeader={true} />
                </div>
              </div>
            </div>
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
        title="Force Torrent Precache"
        message="This triggers the manual torrent precache routine immediately. It will search for and cache torrents for popular content. It runs in the background and may take several minutes. Continue?"
        onConfirm={confirmForcePrecache}
        onCancel={() => setPrecacheDialogOpen(false)}
      />
      <ConfirmationDialog
        isOpen={refreshPrecacheDialogOpen}
        title="Refresh Discovery Metadata"
        message="This will refresh all existing discovery metadata entries (languages, genres, ratings, etc.) from Trakt and TMDB. This updates UI filtering data but does not cache torrents. It runs in the background and may take several minutes. Continue?"
        onConfirm={confirmRefreshPrecache}
        onCancel={() => setRefreshPrecacheDialogOpen(false)}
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
