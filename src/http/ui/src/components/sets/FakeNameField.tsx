import { Autocomplete } from "@mui/material";
import { B4TextField, type B4TextFieldProps } from "@b4.fields";

const NAMES = ["vk.com", "ya.ru", "ok.ru", "2gis.ru", "www.wildberries.ru", "www.google.com"];

interface FakeNameFieldProps extends Omit<B4TextFieldProps, "value" | "onChange"> {
  value: string;
  onChange: (value: string) => void;
}

export const FakeNameField = ({ value, onChange, disabled, ...field }: FakeNameFieldProps) => (
  <Autocomplete
    freeSolo
    size="small"
    options={NAMES}
    value={value}
    inputValue={value}
    disabled={disabled}
    onChange={(_, name) => onChange(name ?? "")}
    onInputChange={(_, name, reason) => {
      if (reason === "input") onChange(name);
    }}
    renderInput={(params) => <B4TextField {...params} {...field} placeholder={NAMES[0]} />}
  />
);
