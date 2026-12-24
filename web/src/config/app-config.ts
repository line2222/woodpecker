import packageJson from "../../package.json";

const currentYear = new Date().getFullYear();

export const APP_CONFIG = {
  name: "Woodpecker",
  version: packageJson.version,
  copyright: `© ${currentYear}, Woodpecker.`,
  meta: {
    title: "Woodpecker 啄木鸟 — AI 自主渗透测试系统",
    description: "Woodpecker（啄木鸟）— LLM 驱动的自主渗透测试系统控制台",
  },
};
