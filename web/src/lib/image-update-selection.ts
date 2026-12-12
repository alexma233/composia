export function parseManualImageTag(input: string) {
  if (!input.trim()) return undefined;
  const [name, tag, extra] = input.split("=");
  const imageName = name.trim();
  const targetTag = tag?.trim();
  // Docker tags use the distribution/reference tag grammar.
  if (
    extra !== undefined ||
    !imageName ||
    !targetTag ||
    !/^[\w][\w.-]{0,127}$/.test(targetTag)
  )
    return null;
  return { imageName, targetTag };
}
