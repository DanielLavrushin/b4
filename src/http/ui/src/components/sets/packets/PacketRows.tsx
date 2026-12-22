import { Fragment } from "react";
import { Box, ButtonBase, Typography } from "@mui/material";
import { alpha } from "@mui/material/styles";
import { useTranslation } from "react-i18next";
import type { TFunction } from "i18next";
import { colors, facets, fonts } from "@design";
import type { PreviewPacket } from "@models/setPreview";
import { measureText, useElementWidth } from "@common/charts/measure";
import { FieldBlocks, NameLetters, useLabelRoom } from "./FieldBlocks";
import { rowPick, type RowPick } from "./panelModel";
import {
  beforeStream,
  clearLabels,
  formatDuration,
  nameBytes,
  packetGroups,
  packetSpan,
  pieceLetters,
  readableScale,
  realBytes,
  serverView,
  timelineGaps,
  type ByteScale,
  type Gap,
  type NameBytes,
  type ServerRun,
  type ServerView,
} from "./previewModel";

export const PACKET_ROW_SX = {
  display: "grid",
  gridTemplateColumns: {
    xs: "52px minmax(0, 1fr)",
    sm: "72px 210px minmax(0, 1fr)",
  },
  gridTemplateAreas: {
    xs: `"time name" "time track"`,
    sm: `"time name track"`,
  },
  columnGap: 2,
  rowGap: 0.5,
  alignItems: "center",
  px: 1,
} as const;

const MONO = { fontFamily: fonts.mono, fontSize: 11 } as const;
const RAIL = alpha(colors.text.primary, 0.35);

const railSx = (
  top: number | string,
  bottom: number | string,
  dashed: boolean,
) => ({
  gridArea: "time",
  position: "relative",
  alignSelf: "stretch",
  display: "flex",
  alignItems: "center",
  justifyContent: "flex-end",
  "&::after": {
    content: '""',
    position: "absolute",
    right: -8,
    top,
    bottom,
    borderLeft: `1px ${dashed ? "dashed" : "solid"} ${RAIL}`,
  },
});

const CutLines = ({
  cuts,
  scale,
  overhang,
}: {
  cuts: number[];
  scale: ByteScale;
  overhang: number;
}) =>
  cuts.map((c) => (
    <Box
      key={c}
      sx={{
        position: "absolute",
        left: `${scale.at(c) * 100}%`,
        top: -overhang,
        bottom: -overhang,
        borderLeft: `1px dotted ${alpha(colors.primaryLight, 0.35)}`,
      }}
    />
  ));

const GapRow = ({
  gap,
  cuts,
  scale,
  first,
}: {
  gap: Gap;
  cuts: number[];
  scale: ByteScale;
  first: boolean;
}) => {
  const { t } = useTranslation();
  const wait = formatDuration(gap.us);
  return (
    <Box
      sx={{
        ...PACKET_ROW_SX,
        gridTemplateAreas: { xs: `"time name"`, sm: `"time name track"` },
        rowGap: 0,
        height: gap.height,
      }}
    >
      <Box sx={railSx(first ? "50%" : 0, 0, true)}>
        {gap.label && (
          <Typography
            sx={{
              ...MONO,
              color: colors.text.secondary,
              lineHeight: 1,
              whiteSpace: "nowrap",
            }}
          >
            +{wait.value} {t(`sets.packets.unit.${wait.unit}`)}
          </Typography>
        )}
      </Box>
      <Box
        sx={{
          gridArea: "track",
          position: "relative",
          alignSelf: "stretch",
          display: { xs: "none", sm: "block" },
        }}
      >
        {scale.total > 0 && <CutLines cuts={cuts} scale={scale} overhang={0} />}
      </Box>
    </Box>
  );
};

function details(
  p: PreviewPacket,
  t: TFunction,
  baseTtl: number | undefined,
  showWindow: boolean,
): string[] {
  const out: string[] = [];
  if (showWindow && !p.fake && !p.frag_offset) out.push(`win ${p.window}`);
  if (p.step === "window" && !p.layout?.length) out.push(`win ${p.window}`);
  if (p.flags?.length) out.push(p.flags.join(" "));
  if (p.len > 0) out.push(t("sets.packets.badge.bytes", { count: p.len }));
  if (p.fake && p.ttl !== baseTtl) out.push(`TTL ${p.ttl}`);
  if (p.bad_checksum) out.push(t("sets.packets.badge.badChecksum"));
  if (p.md5) out.push("MD5");
  if (p.ts_delta)
    out.push(p.ts_delta < 0 ? t("sets.packets.badge.oldTimestamp") : `TS +${p.ts_delta}`);
  if (p.overlap)
    out.push(t("sets.packets.badge.overlap", { count: p.overlap }));
  if (p.fragment) out.push(t("sets.packets.badge.fragment"));
  return out;
}

const sequence = (p: PreviewPacket, t: TFunction) =>
  beforeStream(p) ? t("sets.packets.badge.oldSequence") : `seq ${p.seq}`;

function packetName(p: PreviewPacket, t: TFunction): string {
  const bytes = realBytes(p);
  if (!bytes) return t(`sets.packets.step.${p.step}`);
  const [from, to] = bytes;
  return from === to
    ? t("sets.packets.step.byte", { from })
    : t("sets.packets.step.bytes", { from, to });
}

const SynOptions = ({ p }: { p: PreviewPacket }) => {
  const { t } = useTranslation();
  const parts = [
    `win ${p.window}`,
    p.scale >= 0 ? `wscale ${p.scale}` : t("sets.packets.badge.noScale"),
    p.sack ? "SACK" : t("sets.packets.badge.noSack"),
  ];
  return (
    <Typography
      sx={{ ...MONO, color: colors.text.secondary, gridArea: "track" }}
      noWrap
    >
      {parts.join(" · ")}
    </Typography>
  );
};

const Caption = ({ items }: { items: string[] }) => (
  <Typography
    sx={{
      ...MONO,
      color: colors.text.secondary,
      lineHeight: "16px",
      overflowWrap: "anywhere",
    }}
  >
    {items.join(" · ")}
  </Typography>
);

const FakeMap = ({ p }: { p: PreviewPacket }) => {
  const [ref, width] = useElementWidth<HTMLDivElement>();
  const name = nameBytes(p);
  const room = useLabelRoom(name, width);
  const layout = p.layout ?? [];
  const scale = readableScale(
    p.len,
    layout,
    [],
    name && [name.start, name.start + name.text.length],
    room,
  );
  return (
    <Box
      ref={ref}
      sx={{
        position: "relative",
        height: 18,
        boxSizing: "border-box",
        border: `1px dashed ${facets.fake}`,
        borderRadius: 0.5,
        overflow: "hidden",
      }}
    >
      <FieldBlocks layout={layout} scale={scale} width={width} name={name} fake />
    </Box>
  );
};

const Track = ({
  p,
  scale,
  cuts,
  payload,
  name,
  width,
}: {
  p: PreviewPacket;
  scale: ByteScale;
  cuts: number[];
  payload?: string;
  name?: NameBytes;
  width: number;
}) => {
  const { t } = useTranslation();
  if (p.fake && p.layout?.length)
    return (
      <Box sx={{ gridArea: "track", minWidth: 0 }}>
        <FakeMap p={p} />
        <Caption
          items={[
            sequence(p, t),
            ...(p.step === "window" ? [`win ${p.window}`] : []),
            ...(p.sni ? [`SNI ${p.sni}`] : []),
            ...(payload ? [payload] : []),
          ]}
        />
      </Box>
    );
  const span = packetSpan(p, scale);
  if (!span) return null;
  const tone = p.fake ? facets.fake : facets.split;
  const letters = pieceLetters(p, name);
  const lettersAt = letters ? scale.at(letters.start) : 0;
  const lettersShare = letters ? scale.at(letters.start + letters.text.length) - lettersAt : 0;
  return (
    <Box sx={{ position: "relative", gridArea: "track", minWidth: 0 }}>
      <CutLines cuts={cuts} scale={scale} overhang={6} />
      <Box sx={{ position: "relative", height: 18 }}>
        {span.outside && (
          <Typography
            component="span"
            sx={{
              ...MONO,
              position: "absolute",
              top: 0,
              lineHeight: "18px",
              color: colors.text.primary,
              zIndex: 1,
              ...(span.left >= 100 ? { right: 8 } : { left: 8 }),
            }}
          >
            {sequence(p, t)}
          </Typography>
        )}
        {span.width === 0 ? (
          <Box
            sx={{
              position: "absolute",
              left: `${span.left}%`,
              top: 0,
              bottom: 0,
              width: 3,
              ml: "-1px",
              bgcolor: tone,
              opacity: span.outside ? 0.5 : 1,
            }}
          />
        ) : (
          <Box
            sx={{
              position: "absolute",
              top: 0,
              bottom: 0,
              left: `${span.left}%`,
              width: `${span.width}%`,
              minWidth: 3,
              boxSizing: "border-box",
              borderRadius: 0.5,
              overflow: "hidden",
              opacity: span.outside ? 0.45 : 1,
              ...(p.fake
                ? { border: `1px dashed ${tone}`, bgcolor: alpha(tone, 0.18) }
                : { bgcolor: tone }),
              ...(span.clippedLeft && {
                borderTopLeftRadius: 0,
                borderBottomLeftRadius: 0,
              }),
              ...(span.clippedRight && {
                borderTopRightRadius: 0,
                borderBottomRightRadius: 0,
              }),
            }}
          >
            {span.pattern > 0 && (
              <Box
                sx={{
                  position: "absolute",
                  left: 0,
                  top: 0,
                  bottom: 0,
                  width: `${span.pattern}%`,
                  backgroundImage: `repeating-linear-gradient(135deg, ${alpha(colors.text.primary, 0.45)} 0 2px, transparent 2px 5px)`,
                }}
              />
            )}
          </Box>
        )}
        {letters && (
          <Box
            sx={{
              position: "absolute",
              top: 0,
              bottom: 0,
              left: `${lettersAt * 100}%`,
              width: `${lettersShare * 100}%`,
              display: "flex",
              alignItems: "center",
              color: colors.text.primary,
            }}
          >
            <NameLetters text={letters.text} width={lettersShare * width} />
          </Box>
        )}
      </Box>
      {payload && <Caption items={[payload]} />}
    </Box>
  );
};

const PIECE_LABEL_PX = 10;

function runTitle(r: ServerRun, t: TFunction): string {
  const range = { from: r.start, to: r.end - 1, n: r.piece };
  const kind = !r.piece ? "missing" : r.contested ? "contested" : "piece";
  const size = r.end - r.start === 1 ? "Byte" : "Range";
  return t(`sets.packets.server.${kind}${size}`, range);
}

const ServerRow = ({
  view,
  scale,
  cuts,
  fakes,
}: {
  view: ServerView;
  scale: ByteScale;
  cuts: number[];
  fakes: boolean;
}) => {
  const { t } = useTranslation();
  const [ref, width] = useElementWidth<HTMLDivElement>();
  const detail = [
    t("sets.packets.badge.bytes", { count: view.received }),
    t("sets.packets.server.pieces", { count: view.pieces }),
    ...(view.inOrder ? [] : [t("sets.packets.server.outOfOrder")]),
    ...(view.contested
      ? [t("sets.packets.server.contested", { count: view.contested })]
      : []),
    ...(view.missing
      ? [t("sets.packets.server.missing", { count: view.missing })]
      : []),
    ...(fakes ? [t("sets.packets.server.noFakes")] : []),
  ].join(" · ");
  const pieces = view.runs.filter((r) => r.piece > 0);
  const clear = clearLabels(
    pieces.map((r) => ({
      x: ((scale.at(r.start) + scale.at(r.end)) / 2) * width,
      px: measureText(String(r.piece), PIECE_LABEL_PX),
    })),
    1,
  );
  const numbered = new Set(pieces.filter((_, i) => clear.has(i)));
  return (
    <Box
      sx={{
        ...PACKET_ROW_SX,
        py: 1,
        mt: 1,
        borderTop: `1px solid ${colors.border.light}`,
      }}
    >
      <Box sx={{ gridArea: "time" }} />
      <Box sx={{ minWidth: 0, gridArea: "name" }}>
        <Typography variant="body2" noWrap sx={{ fontWeight: 600 }}>
          {t("sets.packets.server.title")}
        </Typography>
        <Typography
          sx={{ ...MONO, color: colors.text.disabled, display: "block" }}
        >
          {detail}
        </Typography>
      </Box>
      <Box
        ref={ref}
        sx={{ position: "relative", height: 18, gridArea: "track" }}
      >
        <CutLines cuts={cuts} scale={scale} overhang={6} />
        {view.runs.map((r) => {
          const left = scale.at(r.start);
          const share = scale.at(r.end) - left;
          return (
            <Box
              key={r.start}
              title={runTitle(r, t)}
              sx={{
                position: "absolute",
                top: 0,
                bottom: 0,
                left: `${left * 100}%`,
                width: `calc(${share * 100}% - 1px)`,
                minWidth: 2,
                boxSizing: "border-box",
                borderRadius: 0.5,
                display: "flex",
                alignItems: "center",
                justifyContent: "center",
                ...(r.piece
                  ? {
                      bgcolor: alpha(facets.split, 0.55),
                      border: `1px solid ${facets.split}`,
                    }
                  : { border: `1px dashed ${colors.text.disabled}` }),
                ...(r.contested && {
                  backgroundImage: `repeating-linear-gradient(135deg, ${alpha(colors.text.primary, 0.45)} 0 2px, transparent 2px 5px)`,
                }),
              }}
            >
              {numbered.has(r) && (
                <Typography
                  component="span"
                  sx={{
                    ...MONO,
                    position: "relative",
                    zIndex: 1,
                    flexShrink: 0,
                    fontSize: PIECE_LABEL_PX,
                    lineHeight: 1,
                    color: colors.text.primary,
                  }}
                >
                  {r.piece}
                </Typography>
              )}
            </Box>
          );
        })}
      </Box>
    </Box>
  );
};

interface PacketRowsProps {
  packets: PreviewPacket[];
  scale: ByteScale;
  cuts: number[];
  showWindow?: boolean;
  server?: boolean;
  fakePayload?: string;
  name?: NameBytes;
  width?: number;
  marked?: number;
  opens: (p: PreviewPacket) => boolean;
  onPick: (p: PreviewPacket, el: HTMLElement, row: RowPick) => void;
}

export const PacketRows = ({
  packets,
  scale,
  cuts,
  showWindow = false,
  server = false,
  fakePayload,
  name,
  width = 0,
  marked = -1,
  opens,
  onPick,
}: PacketRowsProps) => {
  const { t } = useTranslation();
  const baseTtl = packets.find((p) => !p.fake)?.ttl;
  const gaps = timelineGaps(packets);
  const view = server ? serverView(packets, scale.total) : null;
  return (
    <Box>
      {packetGroups(packets).map(({ first: i, count }) => {
        const p = packets[i];
        const time = formatDuration(p.at_us);
        const syn = p.flags?.includes("SYN") && !p.flags.includes("ACK");
        const piece = view?.pieceOf[i];
        const detail = [
          ...(piece
            ? [t("sets.packets.server.pieceNumber", { n: piece })]
            : []),
          ...details(p, t, baseTtl, showWindow && !syn),
        ].join(" · ");
        const gap = gaps[i];
        const railTop = i === 0 && !gap.height ? "50%" : -6;
        const railBottom = i + count === packets.length ? "50%" : -6;
        const selected = marked >= i && marked < i + count;
        const rowSx = {
          ...PACKET_ROW_SX,
          width: "100%",
          py: 0.75,
          borderRadius: 1,
          textAlign: "left",
          bgcolor: selected ? colors.accent.primary : undefined,
        } as const;
        const content = (
          <>
            <Box
              sx={{
                ...railSx(railTop, railBottom, false),
                "&::before": {
                  content: '""',
                  position: "absolute",
                  right: -11,
                  top: "50%",
                  width: 7,
                  height: 7,
                  mt: "-3.5px",
                  borderRadius: "50%",
                  bgcolor: colors.text.disabled,
                  zIndex: 1,
                },
              }}
            >
              <Typography
                sx={{
                  ...MONO,
                  color: colors.text.disabled,
                  textAlign: "right",
                }}
              >
                {time.value} {t(`sets.packets.unit.${time.unit}`)}
              </Typography>
            </Box>
            <Box sx={{ minWidth: 0, gridArea: "name" }}>
              <Box sx={{ display: "flex", alignItems: "center", gap: 0.75 }}>
                <Box
                  sx={{
                    width: 8,
                    height: 8,
                    flexShrink: 0,
                    borderRadius: "2px",
                    ...(p.fake
                      ? { border: `1px dashed ${facets.fake}` }
                      : { bgcolor: facets.split }),
                  }}
                />
                <Typography
                  variant="body2"
                  noWrap
                  sx={{ fontWeight: p.fake ? 400 : 600 }}
                >
                  {packetName(p, t)}
                  {count > 1 && ` ×${count}`}
                </Typography>
              </Box>
              <Typography
                sx={{
                  ...MONO,
                  color: colors.text.disabled,
                  display: "block",
                  overflow: "hidden",
                  textOverflow: "ellipsis",
                  whiteSpace: { xs: "normal", sm: "nowrap" },
                }}
                title={detail}
              >
                {detail}
              </Typography>
            </Box>
            {syn ? (
              <SynOptions p={p} />
            ) : (
              <Track
                p={p}
                scale={scale}
                cuts={cuts}
                name={name}
                width={width}
                payload={p.step === "fake_hello" || p.step === "udp_fake" ? fakePayload : undefined}
              />
            )}
          </>
        );
        return (
          <Fragment key={i}>
            {gap.height > 0 && (
              <GapRow gap={gap} cuts={cuts} scale={scale} first={i === 0} />
            )}
            {opens(p) ? (
              <ButtonBase
                component="div"
                onClick={(e) => onPick(p, e.currentTarget, rowPick(packets, i))}
                aria-current={selected || undefined}
                sx={{
                  ...rowSx,
                  "&:hover, &.Mui-focusVisible": {
                    bgcolor: selected ? colors.accent.primaryHover : colors.accent.primaryStrong,
                  },
                }}
              >
                {content}
              </ButtonBase>
            ) : (
              <Box aria-current={selected || undefined} tabIndex={-1} sx={rowSx}>
                {content}
              </Box>
            )}
          </Fragment>
        );
      })}
      {view && (
        <ServerRow
          view={view}
          scale={scale}
          cuts={cuts}
          fakes={packets.some((p) => p.fake)}
        />
      )}
    </Box>
  );
};
