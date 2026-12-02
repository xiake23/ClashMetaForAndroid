package com.github.kr328.clash.core.model

import kotlinx.serialization.Serializable

@Serializable
data class ProfileExtensions(
    val name: String,
    val globalMerge: String = "",
    val globalScript: String = "",
    val profileMerge: String = "",
    val profileScript: String = ""
)
