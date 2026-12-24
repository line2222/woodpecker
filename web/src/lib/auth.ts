const TOKEN_KEY = "woodpecker_token";
const COOKIE_MAX_AGE = 7 * 24 * 60 * 60; // 7 天（秒）

export type CurrentUserRole = "super_admin" | "user";

export interface CurrentUser {
  id: string;
  name: string;
  username: string;
  email: string;
  avatar: string;
  role: CurrentUserRole;
}

export const auth = {
  getToken(): string | null {
    if (typeof window === "undefined") return null;
    // Mock demo：无真实登录，返回一个假 token 让路由守卫放行、直接进主界面。
    return localStorage.getItem(TOKEN_KEY) ?? (process.env.NEXT_PUBLIC_MOCK === "1" ? "mock-demo" : null);
  },

  setToken(token: string): void {
    localStorage.setItem(TOKEN_KEY, token);
    // 同步写 cookie，供 Next.js middleware 服务端读取
    document.cookie = `${TOKEN_KEY}=${encodeURIComponent(token)}; path=/; max-age=${COOKIE_MAX_AGE}; SameSite=Lax`;
  },

  clearToken(): void {
    localStorage.removeItem(TOKEN_KEY);
    document.cookie = `${TOKEN_KEY}=; path=/; max-age=0`;
  },

  // 从 JWT payload 读取当前用户（仅用于展示；权限由后端按 users 表校验）。
  getCurrentUser(): CurrentUser | null {
    const token = this.getToken();
    if (!token) return null;
    try {
      const parts = token.split(".");
      if (parts.length !== 3) return null;
      // base64url → base64
      const payload = JSON.parse(atob(parts[1].replace(/-/g, "+").replace(/_/g, "/")));
      const username: string = payload.sub ?? "Woodpecker";
      const name: string = payload.name || (username.toLowerCase() === "woodpecker" || username.toLowerCase() === "artex" ? "超级管理员" : username);
      const role: CurrentUserRole =
        payload.role === "super_admin" || payload.role === "user"
          ? payload.role
          : (username.toLowerCase() === "woodpecker" || username.toLowerCase() === "artex")
            ? "super_admin"
            : "user";
      return {
        id: String(payload.uid ?? "0"),
        name,
        username,
        email: "",
        avatar: "",
        role,
      };
    } catch {
      return null;
    }
  },
};
