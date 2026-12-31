import { Route, Routes } from 'react-router-dom';
import Layout from './components/Layout.js';
import { ToastProvider } from './components/Toast.js';
import Dashboard from './pages/Dashboard.js';
import Events from './pages/Events.js';
import MonitorDetail from './pages/MonitorDetail.js';
import Monitors from './pages/Monitors.js';
import Settings from './pages/Settings.js';

export default function App(): React.JSX.Element {
  return (
    <ToastProvider>
      <Routes>
        <Route element={<Layout />}>
          <Route path="/" element={<Dashboard />} />
          <Route path="/monitors" element={<Monitors />} />
          <Route path="/monitors/:id" element={<MonitorDetail />} />
          <Route path="/events" element={<Events />} />
          <Route path="/settings" element={<Settings />} />
        </Route>
      </Routes>
    </ToastProvider>
  );
}
