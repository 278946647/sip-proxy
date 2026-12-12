// 构建时由 vite.config.ts 的 define 注入 package.json 版本号；未定义时回退 dev。
declare const __APP_VERSION__: string | undefined;

export const APP_VERSION = __APP_VERSION__ ?? "dev";
