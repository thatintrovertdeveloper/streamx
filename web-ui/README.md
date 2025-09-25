# StreamX Web UI

Modern web interface for StreamX addon management built with React, TypeScript, and Material-UI.

## 🚀 Features

- **Dashboard**: Real-time system overview with cache statistics and performance metrics
- **Cache Management**: Monitor and manage all cache types (torrent, metadata, Trakt, episode discovery)
- **Configuration**: Configure Prowlarr, Trakt, Transmission, and system settings
- **Logs**: Real-time log viewing and analysis (coming soon)
- **System**: Health monitoring and performance metrics
- **Responsive Design**: Works perfectly on desktop, tablet, and mobile devices

## 🛠️ Tech Stack

- **Frontend**: React 18 + TypeScript
- **UI Framework**: Material-UI (MUI) v5
- **Routing**: React Router v6
- **Data Fetching**: TanStack Query (React Query)
- **HTTP Client**: Axios
- **Build Tool**: Vite
- **Charts**: Recharts
- **Icons**: Material-UI Icons

## 📦 Installation

1. **Install dependencies:**
   ```bash
   npm install
   ```

2. **Start development server:**
   ```bash
   npm run dev
   ```

3. **Open your browser:**
   Navigate to `http://localhost:5173`

## 🔧 Available Scripts

- `npm run dev` - Start development server with hot reload
- `npm run build` - Build for production
- `npm run preview` - Preview production build
- `npm run lint` - Run ESLint
- `npm run lint:fix` - Fix ESLint errors
- `npm run type-check` - Run TypeScript type checking
- `npm run test` - Run tests
- `npm run test:run` - Run tests once
- `npm run test:watch` - Run tests in watch mode

## 🏗️ Project Structure

```
web-ui/
├── public/                 # Static assets
├── src/
│   ├── components/         # Reusable UI components
│   │   ├── common/         # Shared components (StatsCard, etc.)
│   │   ├── layout/         # Layout components (Header, Sidebar, Footer)
│   │   ├── dashboard/      # Dashboard-specific components
│   │   ├── cache/          # Cache management components
│   │   └── ...
│   ├── pages/              # Page-level components
│   │   ├── Dashboard.tsx   # Main dashboard
│   │   ├── Cache.tsx       # Cache management
│   │   ├── Config.tsx      # Configuration
│   │   ├── Logs.tsx        # Log viewer
│   │   ├── System.tsx      # System information
│   │   └── NotFound.tsx    # 404 page
│   ├── hooks/              # Custom React hooks
│   ├── services/           # API services and utilities
│   │   └── api.ts          # API client and types
│   ├── types/              # TypeScript type definitions
│   ├── utils/              # Utility functions
│   └── styles/             # Global styles and theme
│       └── index.css       # Global CSS
├── package.json            # Dependencies and scripts
├── vite.config.ts          # Vite configuration
├── tsconfig.json           # TypeScript configuration
└── index.html              # Main HTML file
```

## 🔌 API Integration

The web UI communicates with the StreamX backend API via:

- **Base URL**: `http://localhost:7000` (configurable via `VITE_API_BASE_URL`)
- **Endpoints**: `/api/v1/*` (proxied in development)
- **Authentication**: API key or session-based (handled by backend)

### Key API Endpoints

- `GET /api/v1/cache/stats` - Cache statistics
- `GET /api/v1/cache/content` - Cache entries
- `GET /api/v1/config` - Configuration
- `GET /api/v1/system/info` - System information
- `GET /api/v1/system/health` - Health checks
- `GET /api/v1/logs` - Log entries

## 🎨 Design System

### Theme
- **Primary Color**: Blue (#1976d2)
- **Secondary Color**: Pink (#dc004e)
- **Typography**: System font stack with fallbacks
- **Border Radius**: 8px (components), 12px (cards)
- **Spacing**: 8px base unit

### Components
- **Cards**: Rounded corners, subtle shadows, hover effects
- **Buttons**: Contained (primary), Outlined, Text variants
- **Tables**: Striped rows, sortable columns, pagination
- **Forms**: Material-UI form components with validation

## 🔧 Development

### Environment Variables

Create a `.env` file in the root directory:

```env
VITE_API_BASE_URL=http://localhost:7000
VITE_APP_TITLE=StreamX Admin
```

### Code Style

- **TypeScript**: Strict mode with explicit types
- **ESLint**: Configured with React and TypeScript rules
- **Prettier**: Code formatting (via ESLint)
- **Import Order**: Grouped by external, internal, relative

### Adding New Components

1. Create component in appropriate directory
2. Use TypeScript interfaces for props
3. Follow Material-UI design patterns
4. Add to component exports if reusable
5. Write unit tests (optional)

## 🚀 Production Build

1. **Build the application:**
   ```bash
   npm run build
   ```

2. **Preview the build:**
   ```bash
   npm run preview
   ```

3. **Deploy**: Copy the `dist` folder to your web server

## 📱 Responsive Design

The web UI is fully responsive and works on:
- **Desktop**: Full layout with sidebar
- **Tablet**: Collapsible sidebar, optimized spacing
- **Mobile**: Mobile-friendly navigation, touch-optimized

## 🔒 Security

- **CORS**: Configured for development proxy
- **Content Security Policy**: Implemented in production
- **Input Validation**: Client and server-side validation
- **HTTPS**: Enforced in production

## 🧪 Testing

```bash
# Run tests
npm test

# Run tests in watch mode
npm run test:watch

# Run tests once
npm run test:run
```

## 🤝 Contributing

1. Follow the established code style
2. Write clear commit messages
3. Test your changes thoroughly
4. Update documentation as needed

## 📄 License

This project is part of StreamX and follows the same license terms.

## 🔗 Links

- **StreamX Repository**: [GitHub](https://github.com/your-repo/streamx)
- **Documentation**: [StreamX Docs](https://docs.streamx.app)
- **API Reference**: [StreamX API](https://api.streamx.app)
