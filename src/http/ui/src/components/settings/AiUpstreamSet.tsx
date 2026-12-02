import { useTranslation } from "react-i18next";
import { B4FieldMessage, B4Select } from "@b4.elements";
import { B4Config, B4SetConfig } from "@models/config";
import { missingSetChoice } from "@utils";

const routesViaProxy = (set: B4SetConfig) =>
  !!set.routing?.enabled && set.routing.mode === "proxy";

const problemOf = (chosen: string, set: B4SetConfig | undefined) => {
  if (chosen === "") return null;
  if (!set) return { key: "settings.Ai.upstreamSetMissing" };
  if (!set.enabled)
    return { key: "settings.Ai.upstreamSetDisabled", name: set.name };
  if (!routesViaProxy(set))
    return { key: "settings.Ai.upstreamSetNotProxyProblem", name: set.name };
  if (!(set.routing.upstream?.port > 0))
    return { key: "settings.Ai.upstreamSetIncomplete", name: set.name };
  return null;
};

interface AiUpstreamSetProps {
  config: B4Config;
  disabled?: boolean;
  onChange: (field: string, value: string) => void;
}

export const AiUpstreamSet = ({
  config,
  disabled,
  onChange,
}: AiUpstreamSetProps) => {
  const { t } = useTranslation();
  const chosen = config.system.ai?.upstream_set ?? "";
  const problem = problemOf(
    chosen,
    config.sets.find((set) => set.id === chosen),
  );

  const options = [
    {
      value: "",
      label: t("settings.Ai.upstreamSetNone"),
      note: t("settings.Ai.upstreamSetNoneNote"),
    },
    ...missingSetChoice(chosen, config.sets, t("settings.Ai.upstreamSetGone")),
    ...config.sets
      .filter((set) => set.id === chosen || routesViaProxy(set))
      .map((set) => ({
        value: set.id,
        label: set.name,
        note: !routesViaProxy(set)
          ? t("settings.Ai.upstreamSetNotProxy")
          : set.enabled
            ? undefined
            : t("settings.Ai.upstreamSetOff"),
        disabled: set.id !== chosen && !set.enabled,
      })),
  ];

  return (
    <B4Select
      value={chosen}
      path="system.ai.upstream_set"
      aiTopic="system.ai.upstream_set"
      disabled={disabled}
      onChange={(e) =>
        onChange("system.ai.upstream_set", String(e.target.value))
      }
      options={options}
      helperText={t(
        chosen === ""
          ? "settings.Ai.upstreamSetNoneHelp"
          : "settings.Ai.upstreamSetHelp",
      )}
      message={
        problem ? (
          <B4FieldMessage>
            {t(problem.key, { name: problem.name })}
          </B4FieldMessage>
        ) : undefined
      }
    />
  );
};
