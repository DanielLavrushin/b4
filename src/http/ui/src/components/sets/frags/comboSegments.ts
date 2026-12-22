import type { ComboFragConfig } from "@models/config";

export const comboSegmentCount = (
  combo: Pick<ComboFragConfig, "first_byte_split" | "extension_split">,
  middleSni: boolean,
): number =>
  1 +
  Number(combo.first_byte_split) +
  Number(combo.extension_split) +
  (middleSni ? 2 : 0);
