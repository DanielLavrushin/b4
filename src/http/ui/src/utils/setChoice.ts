export const missingSetChoice = (
  chosen: string,
  sets: readonly { id: string }[],
  label: string,
) =>
  chosen !== "" && !sets.some((set) => set.id === chosen)
    ? [{ value: chosen, label }]
    : [];
