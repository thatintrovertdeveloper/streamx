# Web UI Quick Wins - Immediate Actions

## Priority 1: Remove Unused Components (30 min)
**Impact**: Reduces bundle size by ~30-40%

### Files to Delete:
```
web-ui-new/src/components/DatabaseTestSuite.tsx
web-ui-new/src/components/APIDiagnostics.tsx
web-ui-new/src/components/CacheKeyDebugger.tsx
web-ui-new/src/components/PerformanceAnalysis.tsx
web-ui-new/src/components/PerformanceOptimizer.tsx
web-ui-new/src/components/ServerLogAnalysis.tsx
web-ui-new/src/components/TestingGuide.tsx
web-ui-new/src/components/TestResultsSummary.tsx
web-ui-new/src/components/DatabaseAnalytics.tsx
web-ui-new/src/components/DatabaseFilters.tsx
web-ui-new/src/components/DatabaseMaintenancePanel.tsx
```

**Action**: Delete these files, verify build still works.

---

## Priority 2: Fix formatBytes Duplication (15 min)
**Impact**: Reduces code duplication, improves maintainability

### Files to Update:
1. `web-ui-new/src/components/DataTable.tsx` (line 36)
2. `web-ui-new/src/pages/ItemDetailsPage.tsx` (line 187)

**Change**: Remove local `formatBytes` function, add import:
```typescript
import { formatBytes } from '../utils/format'
```

---

## Priority 3: Remove Debug Panel (10 min)
**Impact**: Removes unnecessary code from production

### File: `web-ui-new/src/pages/DatabaseTab.tsx`

**Remove**:
- Line 48-49: `debugEnabled` check
- Lines 492-532: Debug panel JSX

---

## Priority 4: Fix TraktSearchTab Pagination (1 hour)
**Impact**: Reduces API payload by 83% (312 → 52 items), faster loads

### File: `web-ui-new/src/pages/TraktSearchTab.tsx`

**Change line 89**:
```typescript
// Before
limit: 312, // Fetch 312 total items (6 × 52)

// After  
limit: 52, // Fetch only current page
```

**Remove lines 355-365** (client-side pagination logic):
```typescript
// Remove getResults() function that slices array
// Use items directly from API response
```

**Update line 367**:
```typescript
// Before
const results = getResults()

// After
const results = searchQuery.data?.items || []
```

---

## Priority 5: Simplify DatabaseTab Actions (30 min)
**Impact**: Reduces UI clutter, improves UX

### File: `web-ui-new/src/pages/DatabaseTab.tsx`

**Group actions**:
- "Refresh" dropdown: Renew Torrents, Force Refresh
- "Manage" dropdown: Find Missing, Delete Selected
- Move "Full DB Prune" to "Advanced" section

---

## Summary

**Total Time**: ~2.5 hours
**Bundle Size Reduction**: ~30-40%
**Performance Improvement**: ~20-30% faster loads
**Code Reduction**: ~2000 lines

**Next Steps**: See `WEB_UI_REFACTORING_PLAN.md` for complete refactoring plan.

