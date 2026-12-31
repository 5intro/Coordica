// Keep blank interior lines so server-reported indices refer to the text field.
// A final newline is an editing convenience, not another scope entry.
export function scopeLines(value: string): string[] {
  const entries = value.split(/\r\n?|\n/).map(line => line.trim());
  while (entries.length > 1 && entries.at(-1) === '') entries.pop();
  return entries;
}
export const scopeInputHint = '仓库相对路径，一行一个具体文件或已授权目录/**；不支持文件名和中间目录通配符。';
