// Segmented picks one of a few views of the same thing, such as a time range.
export function Segmented<T extends string>({
  label,
  options,
  value,
  onChange,
  mono,
}: {
  label: string;
  options: readonly T[];
  value: T;
  onChange: (value: T) => void;
  mono?: boolean;
}) {
  return (
    <fieldset className="flex min-w-0 flex-wrap gap-0.5 rounded-md border border-line p-0.5">
      <legend className="sr-only">{label}</legend>
      {options.map((option) => (
        <button
          key={option}
          type="button"
          aria-pressed={option === value}
          onClick={() => onChange(option)}
          className={`h-7 rounded px-2 sm:px-2.5 text-[12.5px] transition-colors ${mono ? "num" : ""} ${option === value ? "bg-ink/10 text-ink" : "text-dim hover:text-ink"}`}
        >
          {option}
        </button>
      ))}
    </fieldset>
  );
}
