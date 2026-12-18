/**
 * Reads a multipart request the way the server would: string entries become `fields`, Blob
 * entries become `files` (keyed by the field name; jsdom loses the file name), read as text.
 */
export async function readMultipart(
  request: Request,
): Promise<{ fields: Record<string, string>; files: Record<string, string> }> {
  const fields: Record<string, string> = {};
  const files: Record<string, string> = {};
  const reads: Array<Promise<void>> = [];
  for (const [name, value] of (await request.formData()).entries()) {
    if (typeof value === 'string') fields[name] = value;
    else reads.push(value.text().then((text) => void (files[name] = text)));
  }
  await Promise.all(reads);
  return { fields, files };
}
