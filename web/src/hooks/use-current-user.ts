"use client";

import { useEffect, useState } from "react";

import { api } from "@/lib/api";
import { auth, type CurrentUser, type CurrentUserRole } from "@/lib/auth";

const FALLBACK: CurrentUser = {
  id: "0",
  name: "Woodpecker",
  username: "Woodpecker",
  email: "",
  avatar: "",
  role: "super_admin",
};

export function useCurrentUser(): CurrentUser {
  const [user, setUser] = useState<CurrentUser>(FALLBACK);

  useEffect(() => {
    const u = auth.getCurrentUser();
    if (u) setUser(u);
    // 以后端 users 表为准刷新显示名/角色（例如管理员刚调整了角色）。
    api
      .me()
      .then(({ user: me }) => {
        if (!me) return;
        setUser({
          id: me.id,
          name: me.display_name || me.username,
          username: me.username,
          email: "",
          avatar: "",
          role: (me.role === "user" ? "user" : "super_admin") as CurrentUserRole,
        });
      })
      .catch(() => {
        /* 未登录/离线时保留本地解析结果 */
      });
  }, []);

  return user;
}
