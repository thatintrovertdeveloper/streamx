export function formatBytes(bytes: number): string {
  if (bytes === 0) return '0 Bytes'
  const k = 1024
  const sizes = ['Bytes', 'KB', 'MB', 'GB', 'TB']
  const i = Math.floor(Math.log(bytes) / Math.log(k))
  return parseFloat((bytes / Math.pow(k, i)).toFixed(2)) + ' ' + sizes[i]
}

export function extractYearFromTitle(title: string): number | undefined {
  if (!title) return undefined
  const m = title.match(/(?:\(|\b)(19\d{2}|20\d{2})(?:\)|\b)/)
  if (m) return Number(m[1])
  return undefined
}

export interface ParsedTorrentTitle {
  fullTitle: string
  parsedTitle: string
  year: number | null
  quality: string
  resolution: number | null
  season: number | null
  episode: number | null
}

export function parseTorrentTitle(fullTitle: string): ParsedTorrentTitle {
  if (!fullTitle) {
    return {
      fullTitle: '',
      parsedTitle: '',
      year: null,
      quality: 'Unknown',
      resolution: null,
      season: null,
      episode: null
    }
  }

  let year: number | null = null
  let quality = 'Unknown'
  let resolution: number | null = null
  let season: number | null = null
  let episode: number | null = null
  let earliestMetadataIndex = fullTitle.length


  // Find the earliest position where metadata starts (like backend does)
  // This gives us the clean title as everything before that position

  // Extract year - find any 4-digit number starting with 19 or 20
  const currentYear = new Date().getFullYear()
  const yearPattern = /(19\d{2}|20\d{2})/g
  
  let bestYear: { year: number; index: number } | null = null
  
  let match
  while ((match = yearPattern.exec(fullTitle)) !== null) {
    const yearValue = parseInt(match[1], 10)
    if (yearValue >= 1900 && yearValue <= currentYear + 1) {
      const matchIndex = match.index || 0
      
      // Skip years at the very beginning only if they're the first characters
      // Allow years that appear after at least one character (for short titles like "9 (2009)")
      // But skip if year is literally at the start (like "2001: A Space Odyssey")
      if (matchIndex === 0) {
        continue
      }
      
      // Prefer the first year found (earlier position) - first year is usually the release year
      // If multiple years, the first one is most likely the actual release year
      if (!bestYear || matchIndex < bestYear.index) {
        bestYear = { year: yearValue, index: matchIndex }
      }
    }
  }
  
  if (bestYear) {
    year = bestYear.year
    // Set earliestMetadataIndex to the year position to cut title there
    if (bestYear.index < earliestMetadataIndex) {
      earliestMetadataIndex = bestYear.index
    }
  }

  // Extract quality from FULL title (before cutting) - do this early so it affects earliestMetadataIndex
  // Order matters - more specific patterns first
  const qualityPatterns = [
    { pattern: /\b(Blu-?ray\s*Remux|BRRemux|BDRemux|WEBRemux|DLRemux|BDRemux)\b/i, value: 'BluRay REMUX' },
    { pattern: /\b(Blu-?ray|BluRay)\b/i, value: 'BluRay' },
    { pattern: /\b(BRRip|BR-?Rip)\b/i, value: 'BRRip' },
    { pattern: /\b(BDRip|BD-?Rip)\b/i, value: 'BDRip' },
    { pattern: /\b(WEB-?Rip|WEBRip)\b/i, value: 'WEBRip' }, // Check WEBRip before WEB-DL
    { pattern: /\b(WEB(?:-?DL|\s+DL)?|DLMux)\b/i, value: 'WEB-DL' },
    { pattern: /\b(PreDVD|Pre-DVD|Pre\s*DVD)\b/i, value: 'PreDVD' },
    { pattern: /\b(DVDscr|DVD-?Scr|DVD\s*Scr|DVDScr)\b/i, value: 'DVDScr' },
    { pattern: /\b(SCR|Screener)\b/i, value: 'SCR' },
    { pattern: /\b(HD-?Rip|HDRip)\b/i, value: 'HDRip' },
    { pattern: /\b(DVDRip|DVD-?Rip)\b/i, value: 'DVDRip' },
    { pattern: /\b(DVDR|DVD-?R)\b/i, value: 'DVDR' },
    { pattern: /\b(HD-?CAM|CAM)\b/i, value: 'CAM' },
    { pattern: /\b(HD-?T(?:ELE)?S(?:YNC)?|TS-?Rip|Telesync)\b/i, value: 'Telesync' },
    { pattern: /\b(TC|Telecine)\b/i, value: 'TC' },
    { pattern: /\b(HD-?TVRip|TVRip|TV-?Rip)\b/i, value: 'TVRip' },
    { pattern: /\b(PDTV|PD-?TV)\b/i, value: 'PDTV' },
    { pattern: /\b(SDTV|SD-?TV)\b/i, value: 'SDTV' },
    { pattern: /\b(PPVRip|PPV-?Rip)\b/i, value: 'PPVRip' },
    { pattern: /\b(R5|R-?5)\b/i, value: 'R5' },
    { pattern: /\b(VHSSCR|VHS-?SCR|VHS\s*SCR)\b/i, value: 'VHSSCR' },
    { pattern: /\b(BD5|BD-?5)\b/i, value: 'BD5' },
    { pattern: /\b(BD9|BD-?9)\b/i, value: 'BD9' },
    { pattern: /\b(HDTV)\b/i, value: 'HDTV' },
    { pattern: /\b(REMUX|Remux)\b/i, value: 'REMUX' },
    { pattern: /\b(DVD)\b/i, value: 'DVD' }
  ]

  for (const { pattern, value } of qualityPatterns) {
    const regex = new RegExp(pattern.source, 'gi')
    const matches = fullTitle.match(regex)
    if (matches) {
      if (quality === 'Unknown') {
        quality = value
      }
      // Find the earliest match position
      const matchIndex = fullTitle.indexOf(matches[0])
      if (matchIndex < earliestMetadataIndex) {
        earliestMetadataIndex = matchIndex
      }
    }
  }

  // Extract season and episode
  const seasonEpisodePatterns = [
    /S(\d{1,2})E(\d{1,3})/gi,  // S01E01, S01E010
    /S(\d{1,2})\s*E(\d{1,3})/gi, // S01 E01, S01 E010
    /(\d{1,2})x(\d{1,3})/gi,    // 1x01, 1x010
    /Season\s+(\d{1,2})\s+Episode\s+(\d{1,3})/gi, // Season 1 Episode 01, Season 1 Episode 010
  ]

  for (const pattern of seasonEpisodePatterns) {
    const match = pattern.exec(fullTitle)
    if (match) {
      season = parseInt(match[1], 10)
      episode = parseInt(match[2], 10)
      break // Use first match found
    }
  }

  // Extract resolution and track earliest position
  const resolutionPatterns = [
    { pattern: /\b(4K|2160p)\b/i, value: 2160 },
    { pattern: /\b(1080p)\b/i, value: 1080 },
    { pattern: /\b(720p)\b/i, value: 720 },
    { pattern: /\b(480p)\b/i, value: 480 },
    { pattern: /\b(360p)\b/i, value: 360 },
    { pattern: /\b(\d{3,4})p\b/i, value: null }
  ]

  for (const { pattern, value } of resolutionPatterns) {
    const regex = new RegExp(pattern.source, 'g')
    let match
    while ((match = regex.exec(fullTitle)) !== null) {
      if (resolution === null) {
        if (value !== null) {
          resolution = value
        } else if (match[1]) {
          const resValue = parseInt(match[1], 10)
          if (resValue >= 240 && resValue <= 4320) {
            resolution = resValue
          }
        }
      }
      const matchIndex = match.index || 0
      if (matchIndex < earliestMetadataIndex) {
        earliestMetadataIndex = matchIndex
      }
    }
  }


  // Also check for common metadata patterns that indicate end of title
  const metadataPatterns = [
    /\b(x264|x265|h264|h265|HEVC|AVC|XviD|DivX)\b/i,
    /\b(AC3|DTS|AAC|MP3|FLAC|TrueHD|Atmos)\b/i,
    /\b(MKV|MP4|AVI|M4V)\b/i,
    /\b(RARBG|ORARBG|YTS|YIFY|GalaxyRG|Garthock|TGx|ETRG|EVO|AMZN|NF|HMAX|DSNP|HULU|ATVP|DDP|RiPRG|GECKOS|DTOne)\b/i,
  ]

  for (const pattern of metadataPatterns) {
    const regex = new RegExp(pattern.source, 'g')
    let match
    while ((match = regex.exec(fullTitle)) !== null) {
      const matchIndex = match.index || 0
      if (matchIndex < earliestMetadataIndex) {
        earliestMetadataIndex = matchIndex
      }
    }
  }

  // Extract clean title as everything before the earliest metadata
  let parsedTitle = fullTitle.substring(0, earliestMetadataIndex).trim()

  // Clean up trailing separators
  parsedTitle = parsedTitle.replace(/[.\-_\[\]()+\s]+$/, '').trim()

  // If parsed title is empty or too short, use full title
  if (!parsedTitle || parsedTitle.length < 3) {
    parsedTitle = fullTitle
  }

  return {
    fullTitle,
    parsedTitle,
    year,
    quality: quality || 'Unknown',
    resolution,
    season,
    episode
  }
}




