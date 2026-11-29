/// <reference types="vite/client" />

interface ImportMetaEnv {
  /** "1" shows Dev sign-in in a production build (for the dev cluster image). */
  readonly VITE_DEV_AUTH?: string;
}

interface ImportMeta {
  readonly env: ImportMetaEnv;
}
