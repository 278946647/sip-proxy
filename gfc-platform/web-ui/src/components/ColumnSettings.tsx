import { Button, Checkbox, Divider, Dropdown, Space, Typography } from "antd";
import { SettingOutlined } from "@ant-design/icons";

export type ColumnOption = { key: string; label: string };

type Props = {
  columns: ColumnOption[];
  value: string[];
  onChange: (keys: string[]) => void;
  /** 最佳适配所有列：显示全部可选项 */
  onReset: () => void;
};

/** Forti 风格的表头列设置齿轮：最佳适配所有列 / 重置表格 / 勾选列。 */
export function ColumnSettings({ columns, value, onChange, onReset }: Props) {
  const toggle = (key: string, checked: boolean) => {
    const next = checked ? [...value, key] : value.filter((k) => k !== key);
    // 保持与 columns 声明顺序一致，避免列序跳动
    onChange(columns.filter((c) => next.includes(c.key)).map((c) => c.key));
  };

  const content = (
    <div
      style={{
        minWidth: 200,
        padding: "8px 4px",
        background: "#fff",
        borderRadius: 8,
        boxShadow: "0 6px 16px rgba(0,0,0,0.12)",
      }}
      onMouseDown={(e) => e.stopPropagation()}
    >
      <Button type="link" size="small" block style={{ textAlign: "left" }} onClick={() => onChange(columns.map((c) => c.key))}>
        最佳适配所有列
      </Button>
      <Button type="link" size="small" block style={{ textAlign: "left" }} onClick={onReset}>
        重置表格
      </Button>
      <Divider style={{ margin: "4px 0" }} />
      <Typography.Text type="secondary" style={{ paddingLeft: 8, fontSize: 12 }}>
        选择列
      </Typography.Text>
      <Space direction="vertical" size={2} style={{ display: "flex", padding: "4px 8px" }}>
        {columns.map((c) => (
          <Checkbox
            key={c.key}
            checked={value.includes(c.key)}
            onChange={(e) => toggle(c.key, e.target.checked)}
          >
            {c.label}
          </Checkbox>
        ))}
      </Space>
    </div>
  );

  return (
    <Dropdown trigger={["click"]} popupRender={() => content} placement="bottomLeft">
      <Button size="small" icon={<SettingOutlined />} title="列设置" />
    </Dropdown>
  );
}
