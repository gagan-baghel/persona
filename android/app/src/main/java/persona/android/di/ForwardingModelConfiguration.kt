package persona.android.di

import persona.core.contracts.api.ModelConfiguration
import persona.core.contracts.api.ModelConfigurationDraft
import persona.core.contracts.api.ModelProfileSaveInput
import persona.core.contracts.api.ModelPurpose
import persona.core.contracts.generated.ModelDirectionPinRequest
import persona.core.contracts.generated.ModelOverrideResetRequest
import persona.core.contracts.generated.ModelOverrideUndoReceipt
import persona.core.contracts.generated.ModelSwitchAllRequest

/**
 * The app's production [ModelConfiguration]: each call goes to a fresh client for the current connection. Most of the
 * interface has an Unsupported (or null) default for older fakes, so every method must be forwarded here, or the shipped
 * app silently loses it: Switch all models never showed because switchSources, switchAll and restoreOverrides were not
 * (#30205). ForwardingModelConfigurationTest fails when a method of the interface is not forwarded.
 */
internal class ForwardingModelConfiguration(private val api: () -> ModelConfiguration) : ModelConfiguration {
    override suspend fun catalog() = api().catalog()
    override suspend fun inheritanceCatalog() = api().inheritanceCatalog()
    override suspend fun purpose(id: String) = api().purpose(id)
    override suspend fun save(purpose: ModelPurpose, draft: ModelConfigurationDraft) = api().save(purpose, draft)
    override suspend fun providerModels(provider: String, refresh: Boolean, machine: String?) =
        api().providerModels(provider, refresh, machine)
    override suspend fun profiles() = api().profiles()
    override suspend fun applyProfile(id: String) = api().applyProfile(id)
    override suspend fun rollbackProfile() = api().rollbackProfile()
    override suspend fun saveProfile(id: String, input: ModelProfileSaveInput) = api().saveProfile(id, input)
    override suspend fun deactivateProfile() = api().deactivateProfile()
    override suspend fun deleteProfile(id: String, revision: Long?) = api().deleteProfile(id, revision)
    override suspend fun clearProfiles(revision: Long?) = api().clearProfiles(revision)
    override suspend fun switchSources() = api().switchSources()
    override suspend fun switchAll(request: ModelSwitchAllRequest) = api().switchAll(request)
    override suspend fun resetOverrides(request: ModelOverrideResetRequest) = api().resetOverrides(request)
    override suspend fun restoreOverrides(receipt: ModelOverrideUndoReceipt) = api().restoreOverrides(receipt)
    override suspend fun directionPins() = api().directionPins()
    override suspend fun putDirectionPin(direction: String, pin: ModelDirectionPinRequest) = api().putDirectionPin(direction, pin)
    override suspend fun deleteDirectionPin(direction: String) = api().deleteDirectionPin(direction)
    override suspend fun conversationPicks() = api().conversationPicks()
    override suspend fun followAcrossAgents() = api().followAcrossAgents()
    override suspend fun setFollowAcrossAgents(on: Boolean) = api().setFollowAcrossAgents(on)
}
