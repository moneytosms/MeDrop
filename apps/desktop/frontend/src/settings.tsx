import type {HomeView} from './ui';

export type SettingsSection = 'general' | 'receiving' | 'sync' | 'clipboard' | 'connection' | 'about';
export type SettingsProps = {home: HomeView, section?: SettingsSection, error?: string, run: (f: () => Promise<unknown>) => void, onBack: () => void, onNotificationsChange: (on: boolean) => void};

// Filled in by the settings screen.
export function SettingsPage(_: SettingsProps) { return null; }
