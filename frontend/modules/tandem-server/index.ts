import { requireOptionalNativeModule } from 'expo-modules-core';

// Runs the app's own servers on an Android phone: the Go backend and the MOTIS
// routing engine, started as processes inside the app. Only present in the
// standalone Android build; null on web, iOS and in Expo Go, where the app
// talks to a backend on the laptop instead.

export type ServerStage =
  | 'unpacking' // first launch after an install: routing data is being copied out of the app
  | 'starting' // servers launched, waiting for them to answer
  | 'ready'
  | 'error';

export interface ServerStatus {
  stage: ServerStage;
  progress: number; // 0..1, while unpacking
  message: string; // what went wrong, when stage is 'error'
}

interface TandemServerModule {
  status(): ServerStatus;
  restart(): void;
}

export const TandemServer = requireOptionalNativeModule<TandemServerModule>('TandemServer');
