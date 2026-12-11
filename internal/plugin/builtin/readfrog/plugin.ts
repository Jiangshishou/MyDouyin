export interface ReadFrogExtensionInfo {
  id: string;
  version: string;
  kind: string;
  baseUrl: string;
  platforms: string[];
  capabilities: string[];
  summary: string;
}

export interface ReadFrogProviderPreset {
  id: string;
  name: string;
  kind: string;
  baseUrl: string;
  defaultModel: string;
}

const SUPPORTED_PLATFORMS = ["youtube", "bilibili", "tiktok"];
const SUPPORTED_CAPABILITIES = [
  "subtitle_translate",
  "subtitle_segment",
  "cloud_asr",
  "video_summary",
];

const PROVIDER_PRESETS: ReadFrogProviderPreset[] = [
  {
    id: "openai",
    name: "OpenAI",
    kind: "openai-compatible",
    baseUrl: "https://api.openai.com/v1",
    defaultModel: "gpt-4.1-mini",
  },
  {
    id: "anthropic",
    name: "Anthropic",
    kind: "anthropic",
    baseUrl: "https://api.anthropic.com",
    defaultModel: "claude-3-5-haiku-latest",
  },
  {
    id: "google",
    name: "Google Gemini",
    kind: "google",
    baseUrl: "https://generativelanguage.googleapis.com",
    defaultModel: "gemini-2.5-flash",
  },
  {
    id: "deepseek",
    name: "DeepSeek",
    kind: "openai-compatible",
    baseUrl: "https://api.deepseek.com/v1",
    defaultModel: "deepseek-chat",
  },
  {
    id: "openrouter",
    name: "OpenRouter",
    kind: "openai-compatible",
    baseUrl: "https://openrouter.ai/api/v1",
    defaultModel: "openai/gpt-4o-mini",
  },
  {
    id: "groq",
    name: "Groq",
    kind: "openai-compatible",
    baseUrl: "https://api.groq.com/openai/v1",
    defaultModel: "llama-3.3-70b-versatile",
  },
  {
    id: "siliconflow",
    name: "SiliconFlow",
    kind: "openai-compatible",
    baseUrl: "https://api.siliconflow.cn/v1",
    defaultModel: "Qwen/Qwen2.5-7B-Instruct",
  },
];

export async function extensionInfo(): Promise<ReadFrogExtensionInfo> {
  const cfgBase =
    typeof host !== "undefined" && typeof host.config === "function"
      ? (host.config().baseUrl || "").trim()
      : "";
  return {
    id: "readfrog",
    version: "1.0.0",
    kind: "subtitle_translator",
    baseUrl: cfgBase || "https://www.readfrog.app",
    platforms: SUPPORTED_PLATFORMS.slice(),
    capabilities: SUPPORTED_CAPABILITIES.slice(),
    summary:
      "Read Frog bilingual video subtitle translation, AI segmentation, cloud ASR, and video summary extension",
  };
}

export async function providerPresets(): Promise<ReadFrogProviderPreset[]> {
  return PROVIDER_PRESETS.map((p) => ({ ...p }));
}

export async function verifyExtension(): Promise<string> {
  const info = await extensionInfo();
  if (!info.id || !info.version || info.capabilities.length === 0) {
    throw new Error("readfrog: invalid extension metadata");
  }
  const presets = await providerPresets();
  if (presets.length === 0) {
    throw new Error("readfrog: missing provider presets");
  }
  return `Read Frog v${info.version} ready (${info.platforms.join(", ")})`;
}
