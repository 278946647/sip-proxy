export interface GroupInUseRef {
  policy_id: string
  policy_name: string
  match_field: string
}

export interface ApiError {
  message: string
  code?: string
  // Present when a delete is blocked because the target is still referenced.
  // GroupInUseError → policy refs; ObjectInUseError → group refs.
  references?: Array<Partial<GroupInUseRef> & { group_id?: string; group_name?: string }>
}

export interface ApiResponse<T> {
  ok: boolean
  data: T
  error?: ApiError
}

export interface OptionItem {
  label: string
  value: string
}
