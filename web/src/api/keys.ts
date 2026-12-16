import { apiClient, pluginPath } from "./client";
import type { KeyPublic, KeyWriteRequest, BindKeyResponse, KeyUsageResponse, CodexAuthListResponse, BatchCodexBindingRequest, BatchCodexBindingResponse } from "../types";

export async function listKeys(): Promise<KeyPublic[]> {
  const c = apiClient();
  const { data } = await c.get<{ keys: KeyPublic[] }>(pluginPath("/keys"));
  return data.keys ?? [];
}

export async function listCodexAuths(): Promise<CodexAuthListResponse> {
  const { data } = await apiClient().get<CodexAuthListResponse>(pluginPath("/codex-auths"));
  return data;
}

export async function batchCodexBinding(req: BatchCodexBindingRequest): Promise<BatchCodexBindingResponse> {
  const { data } = await apiClient().post<BatchCodexBindingResponse>(pluginPath("/keys/codex-binding/batch"), req);
  return data;
}

export async function bindKey(req: KeyWriteRequest): Promise<BindKeyResponse> {
  const c = apiClient();
  const { data } = await c.post<BindKeyResponse>(pluginPath("/keys"), req);
  return data;
}

export async function patchKey(req: KeyWriteRequest): Promise<KeyPublic> {
  const c = apiClient();
  const { data } = await c.patch<{ key: KeyPublic }>(pluginPath("/keys"), req);
  return data.key;
}

export async function deleteKey(id: string): Promise<void> {
  const c = apiClient();
  await c.delete(pluginPath("/keys"), { params: { id } });
}

export interface SyncPlusResult {
  added: number;
  skipped: number;
  renamed: number;
  removed: number;
  total: number;
  added_ids?: string[];
  renamed_ids?: string[];
  removed_ids?: string[];
  warnings?: string[];
}

export async function syncPlusKeys(): Promise<SyncPlusResult> {
  const c = apiClient();
  const { data } = await c.post<SyncPlusResult>(pluginPath("/keys/sync"));
  return data;
}

export interface ResetWindowsResult {
  reset: number;
  ids: string[];
  failed?: string[];
}

export async function resetWindows(ids: string[]): Promise<ResetWindowsResult> {
  const c = apiClient();
  const { data } = await c.post<ResetWindowsResult>(pluginPath("/keys/reset-windows"), { ids });
  return data;
}

export async function fetchKeyUsage(id: string): Promise<KeyUsageResponse> {
  const c = apiClient();
  const { data } = await c.get<KeyUsageResponse>(pluginPath("/keys/usage"), {
    params: { id },
  });
  return data;
}

export function quotaStatus(k: KeyPublic): "ok" | "daily" | "weekly" | "disabled" {
  if (!k.enabled) return "disabled";
  const u = k.usage;
  // Daily first: the backend checks daily before weekly (usage.go OverLimit),
  // so the badge names the same cap that produces the 429 message.
  if (u.daily_limit_usd > 0 && u.daily_usd >= u.daily_limit_usd) return "daily";
  if (u.weekly_limit_usd > 0 && u.weekly_usd >= u.weekly_limit_usd) return "weekly";
  return "ok";
}
