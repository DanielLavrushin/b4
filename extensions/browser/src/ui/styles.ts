import { colors, fonts, typography } from "@design";

export const CONTROL_HEIGHT = 40;

export const fieldSx = {
  "& .MuiOutlinedInput-root": {
    bgcolor: colors.background.dark,
    "& fieldset": { borderColor: colors.border.default },
    "&:hover fieldset": { borderColor: colors.border.medium },
    "&.Mui-focused fieldset": { borderColor: colors.secondary },
  },
  "& .MuiInputLabel-root.Mui-focused:not(.Mui-error)": { color: colors.secondary },
  "& input:-webkit-autofill": {
    WebkitBoxShadow: `0 0 0 100px ${colors.background.dark} inset`,
    WebkitTextFillColor: colors.text.primary,
    caretColor: colors.text.primary,
  },
} as const;

export const type = {
  section: {
    fontSize: 12,
    fontWeight: 700,
    letterSpacing: "0.12em",
    textTransform: "uppercase",
    lineHeight: 1.35,
  },
  site: { fontFamily: fonts.mono, fontSize: "0.8125rem", fontWeight: 600, lineHeight: 1.4, wordBreak: "break-all" },
  mono: { fontFamily: fonts.mono, fontSize: typography.sizes.sm, lineHeight: 1.4, wordBreak: "break-all" },
  hosts: { ...typography.recipes.monoSmall, color: colors.text.secondary },
  note: { fontSize: typography.sizes.sm, lineHeight: 1.4, color: colors.text.secondary },
} as const;

export const countPill = {
  display: "inline-flex",
  alignItems: "center",
  height: 18,
  px: "7px",
  borderRadius: "9px",
  backgroundColor: colors.secondary,
  color: colors.text.tertiary,
  fontFamily: fonts.mono,
  fontSize: 11,
  fontWeight: 700,
} as const;

export const textAction = { px: 0.75, minWidth: 0, flexShrink: 0, whiteSpace: "nowrap" } as const;

export const rowAction = { ...textAction, py: 0, mr: -0.75, minHeight: 24 } as const;
