# StreamX UI Comparison

This document compares the original router-based UI with the new tab-based UI.

## Directory Structure

```
stremio-prowlarr/
├── web-ui/              # Original router-based UI
│   ├── src/
│   │   ├── App.tsx      # Router-based navigation
│   │   ├── pages/       # Individual page components
│   │   └── ...
│   └── package.json     # Port 5173
└── web-ui-new/          # New tab-based UI
    ├── src/
    │   ├── App.tsx      # Tab-based navigation
    │   ├── pages/       # Tab components
    │   └── ...
    └── package.json     # Port 5174
```

## Feature Comparison

| Feature | Original UI | New UI |
|---------|-------------|--------|
| **Navigation** | React Router with links | Tab-based state management |
| **Trakt Search** | Embedded in Dashboard | Dedicated tab with grouping |
| **Dashboard** | Combined search/cache | Pure cache management |
| **Settings** | Full page | Organized tab section |
| **Design** | Functional | Modern, clean |
| **Responsive** | Basic | Mobile-first |
| **State Management** | Complex routing | Simple React state |

## Running Both UIs

### Option 1: Run Separately
```bash
# Terminal 1 - Original UI
cd web-ui
npm install
npm run dev
# Access: http://localhost:5173

# Terminal 2 - New UI  
cd web-ui-new
npm install
npm run dev
# Access: http://localhost:5174
```

### Option 2: Run Both Simultaneously
```bash
# From project root
node run-both-uis.js
```

## Architecture Differences

### Original UI (web-ui/)
- **Router-based**: Uses React Router for navigation
- **Page-based**: Separate pages for Dashboard, Settings, Details
- **Complex State**: URL-based state management
- **Embedded Features**: Trakt search embedded in Dashboard
- **Legacy Design**: Functional but not modern

### New UI (web-ui-new/)
- **Tab-based**: Simple tab switching with React state
- **Component-based**: Self-contained tab components
- **Simple State**: Local React state management
- **Dedicated Features**: Each feature gets its own tab
- **Modern Design**: Clean, responsive, mobile-friendly

## Migration Path

1. **Development**: Both UIs can run simultaneously for comparison
2. **Testing**: Users can test both interfaces
3. **Feedback**: Gather user preferences
4. **Decision**: Choose which UI to keep or maintain both
5. **Production**: Deploy chosen UI or both

## Benefits of Separation

### For Development
- **Independent Development**: Work on new UI without affecting original
- **A/B Testing**: Compare both interfaces with real users
- **Risk Mitigation**: Original UI remains functional during development
- **Clean Architecture**: No mixed code or complex switching logic

### For Users
- **Choice**: Users can choose their preferred interface
- **Gradual Migration**: Familiarize with new UI while keeping original
- **Feedback**: Provide feedback on both interfaces
- **No Disruption**: Original workflow remains unchanged

## Future Considerations

### If Keeping Both
- Maintain separate codebases
- Sync feature parity
- Update documentation for both
- Consider different use cases

### If Migrating to New UI
- Gradually deprecate original UI
- Migrate any missing features
- Update all documentation
- Provide migration guide for users

### If Keeping Original Only
- Remove new UI codebase
- Focus on improving existing UI
- Maintain current architecture
- Update original UI with lessons learned

## Technical Notes

- Both UIs use the same API endpoints
- Both support the same backend functionality
- Both are built with React 18 and TypeScript
- Both use React Query for data fetching
- New UI has no external dependencies beyond original
- Both can be deployed independently

