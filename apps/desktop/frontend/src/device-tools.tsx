import type {Person} from './ui';

export type DeviceToolsProps = {person: Person, run: (f: () => Promise<unknown>) => void};

// Folders kept in sync with this device, and what it may send here.
export function DeviceSync(_: DeviceToolsProps) { return null; }
export function DeviceAccess(_: DeviceToolsProps) { return null; }
