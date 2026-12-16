import type { Requirement, RequirementImport, RequirementOriginal, RequirementOriginalDownload } from '../api.generated';
import { isWriteReceiptUnconfirmed, type ApiClient } from './client';

const maxBytes = 64 * 1024;
const byteCount = (text: string) => new TextEncoder().encode(text).length;

function validName(name: string) {
  return typeof name === 'string' && name === name.trim() && byteCount(name) <= 255
    && /^.+\.(txt|md)$/i.test(name) && !/[\\/:\p{Cc}\p{Bidi_Control}\u2028\u2029]/u.test(name);
}

export async function readOriginal(file: File) {
  if (!validName(file.name)) throw new Error('请选择文件名有效的 .txt 或 .md 规划书。');
  if (file.size > maxBytes) throw new Error('规划书原件不能超过 64 KiB。');
  const bytes = new Uint8Array(await file.arrayBuffer());
  if (bytes.length !== file.size || bytes.length > maxBytes) throw new Error('文件大小已变化，请重新选择。');
  let preview: string;
  try { preview = new TextDecoder('utf-8', { fatal: true }).decode(bytes).replace(/\r\n?/g, '\n'); }
  catch { throw new Error('无法解码规划书，请选择 UTF-8 文本。'); }
  if (!preview.trim() || preview.includes('\0')) throw new Error('规划书不能为空或包含空字符。');
  // Only the editable copy uses normalized text. Keep the BOM and line endings in the upload.
  let binary = '';
  for (let i = 0; i < bytes.length; i += 8192) binary += String.fromCharCode(...bytes.subarray(i, i + 8192));
  return { filename: file.name, size: bytes.length, content_base64: btoa(binary), preview };
}

export function importProblem(title: string, body: string) {
  if ([...title.trim()].length > 200) return '需求标题最多 200 个字符。';
  if (byteCount(body) > maxBytes) return '需求正文不能超过 64 KiB。';
  return '';
}

export async function importRequirement(client: ApiClient, input: RequirementImport) {
  try {
    return await client.write<Requirement>('/requirements/import', input, undefined, {}, (r) =>
      typeof r?.id === 'string' && !!r.id && r.content_revision === 1 && r.title === input.title && r.body === input.body);
  } catch (error) {
    if (!isWriteReceiptUnconfirmed(error)) throw error;
    throw new Error('导入回执未确认。请先核对需求池，或留在本页原样重试。更换文件或修改需求将作为新请求提交。');
  }
}

export function validOriginal(meta: RequirementOriginal) {
  return validName(meta.filename) && meta.content_revision === 1 && Number.isInteger(meta.size_bytes)
    && meta.size_bytes > 0 && meta.size_bytes <= maxBytes && /^[a-f0-9]{64}$/.test(meta.sha256);
}

export async function verifiedOriginal(reply: RequirementOriginalDownload, id: string, meta: RequirementOriginal) {
  const mismatch = new Error('原件与需求记录不符，已停止下载。');
  if (reply?.requirement_id !== id || !reply.original || !validOriginal(meta)
    || reply.original.content_revision !== meta.content_revision || reply.original.filename !== meta.filename
    || reply.original.sha256 !== meta.sha256 || reply.original.size_bytes !== meta.size_bytes
    || typeof reply.content_base64 !== 'string' || reply.content_base64.length !== Math.ceil(meta.size_bytes / 3) * 4) throw mismatch;
  if (!globalThis.crypto?.subtle) throw new Error('请从 HTTPS 或本机回环工作台核对原件摘要。');
  let binary: string;
  try { binary = atob(reply.content_base64); } catch { throw mismatch; }
  if (binary.length !== meta.size_bytes || btoa(binary) !== reply.content_base64) throw mismatch;
  const bytes = Uint8Array.from(binary, c => c.charCodeAt(0));
  const digest = new Uint8Array(await crypto.subtle.digest('SHA-256', bytes));
  if (Array.from(digest, b => b.toString(16).padStart(2, '0')).join('') !== meta.sha256) throw mismatch;
  return new Blob([bytes], { type: 'application/octet-stream' });
}
