// isEnv tells whether mast takes env as an environment.
const isEnv = (env: string) => /^[a-z0-9_-]{1,64}$/.test(env);

// keyEnvs are the environments to make a read-only key for, the open one
// first. That one is from the console's address, which may say anything.
export const keyEnvs = (env: string, envs: string[]) => [...new Set([env, ...envs])].filter(isEnv);
