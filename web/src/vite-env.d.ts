/// <reference types="vite/client" />

interface ImportMetaEnv {
  /** Public origin the SPA, API, MCP endpoint and Swagger docs are served
   *  from in production. Set in web/.env.production; baked in at build time. */
  readonly VITE_PUBLIC_URL?: string
}

interface ImportMeta {
  readonly env: ImportMetaEnv
}
