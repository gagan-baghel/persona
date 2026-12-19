//! HarmonyOS's NAPI binding: the same bincode actions, effects and patches as the C/JNI bindings.
//! The portable registry owns each runtime. Only the `ohos` feature links NAPI, supplied by the device runtime.
//! Dispatch/drain borrow a runtime for the whole call, so close cannot free it mid-call.

pub mod registry;

#[cfg(feature = "ohos")]
mod binding {
    use napi_derive_ohos::napi;
    use napi_ohos::bindgen_prelude::{FnArgs, Result, Status, Uint8Array, Uint8ArraySlice};
    use napi_ohos::threadsafe_function::ThreadsafeFunction;
    use serde::Serialize;
    use serde::de::DeserializeOwned;

    use crate::registry::{self, CoreHost};

    #[napi(catch_unwind)]
    pub fn core_create(
        config: Uint8ArraySlice<'_>,
        changed: ThreadsafeFunction<i64, (), i64, Status, false>,
        effects: ThreadsafeFunction<Uint8Array, (), Uint8Array, Status, false>,
    ) -> Result<i64> {
        registry::create(config.as_ref(), CoreHost::new(changed, effects))
    }

    #[napi(catch_unwind)]
    #[allow(clippy::type_complexity)] // Type aliases are not expanded by napi-derive's TypeScript generator.
    pub fn core_create_with_chat(
        config: Uint8ArraySlice<'_>,
        changed: ThreadsafeFunction<i64, (), i64, Status, false>,
        changed_chat: ThreadsafeFunction<FnArgs<(String, i64)>, (), FnArgs<(String, i64)>, Status, false>,
        effects: ThreadsafeFunction<Uint8Array, (), Uint8Array, Status, false>,
    ) -> Result<i64> {
        registry::create(
            config.as_ref(),
            CoreHost::with_changed_chat(changed, changed_chat, effects),
        )
    }

    #[napi(catch_unwind)]
    pub fn core_dispatch(handle: i64, action: Uint8ArraySlice<'_>) -> Result<bool> {
        registry::dispatch(handle, action.as_ref())
    }

    #[napi(catch_unwind)]
    pub fn core_drain(handle: i64, chat: String) -> Result<Uint8Array> {
        registry::drain(handle, &chat).map(Into::into)
    }

    #[napi(catch_unwind)]
    pub fn core_flush(handle: i64, timeout_millis: u32) -> Result<bool> {
        registry::flush(handle, timeout_millis)
    }

    #[napi(catch_unwind)]
    pub fn core_close(handle: i64) -> Result<()> {
        registry::close(handle)
    }

    #[napi(catch_unwind)]
    pub fn core_config() -> Uint8Array {
        registry::config().into()
    }

    fn from_json<T: DeserializeOwned>(input: &str) -> Result<T> {
        serde_json::from_str(input).map_err(|e| napi_ohos::Error::from_reason(e.to_string()))
    }

    fn to_json<T: Serialize>(value: &T) -> Result<String> {
        serde_json::to_string(value).map_err(|e| napi_ohos::Error::from_reason(e.to_string()))
    }

    #[napi(catch_unwind)]
    pub fn core_project_sort(input: String) -> Result<String> {
        to_json(&persona_core::sort::project(&from_json(&input)?))
    }

    // The old-hub AgentView fallback for one manager's snapshot (`persona_core::state::legacy_views`): the input is
    // `spec/fixtures/agent-view`'s `{sessions, interactions, mutes, quiet}`, the result `{views: [{id, view}]}`.
    #[napi(catch_unwind)]
    pub fn core_project_agent_views(input: String) -> Result<String> {
        let fleet: persona_core::state::LegacyFleet = from_json(&input)?;
        to_json(&serde_json::json!({"views": persona_core::state::legacy_views(&fleet)}))
    }

    #[napi(catch_unwind)]
    pub fn core_project_answer(input: String) -> Result<String> {
        let input: persona_core::answer::Input = from_json(&input)?;
        let transition = persona_core::answer::project(&input)
            .ok_or_else(|| napi_ohos::Error::from_reason("answer: operation has no transition"))?;
        to_json(&transition)
    }

    #[napi(catch_unwind)]
    pub fn core_display_answer(label: String) -> Result<String> {
        // Unlike the object projections, this NAPI function takes the bare option label.
        to_json(&persona_core::answer::display(&label))
    }

    #[napi(catch_unwind)]
    pub fn core_project_stream_chunks(input: String) -> Result<String> {
        to_json(&persona_core::stream_chunks::split(&from_json(&input)?))
    }

    #[napi(catch_unwind)]
    pub fn core_project_stream_repair(input: String) -> Result<String> {
        to_json(&persona_core::stream_repair::project(&from_json(&input)?))
    }

    #[napi(catch_unwind)]
    pub fn core_project_plain_open_fence(input: String) -> Result<String> {
        to_json(&persona_core::stream_repair::plain_open_fence(&from_json(&input)?))
    }

    #[napi(catch_unwind)]
    pub fn core_project_viewed_images(input: String) -> Result<String> {
        to_json(&persona_core::viewed_images::project(&from_json(&input)?))
    }

    #[napi(catch_unwind)]
    pub fn core_project_recents(input: String) -> Result<String> {
        to_json(&persona_core::recents::input_fixture(&from_json(&input)?))
    }

    #[napi(catch_unwind)]
    pub fn core_project_task_index(input: String) -> Result<String> {
        to_json(&persona_core::task_index::project(&from_json(&input)?))
    }

    #[napi(catch_unwind)]
    pub fn core_project_turns(input: String) -> Result<String> {
        to_json(&persona_core::turns::project(&from_json(&input)?))
    }

    #[napi(catch_unwind)]
    pub fn core_project_markdown(input: String) -> Result<String> {
        to_json(&persona_core::markdown::project(&from_json(&input)?))
    }
}
