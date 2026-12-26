// Copyright 2026, Asterisk4Magisk contributors
// SPDX-License-Identifier: GPL-3.0

@file:Suppress("UnstableApiUsage")

import com.android.build.api.dsl.ApplicationExtension

plugins {
    alias(libs.plugins.android.application) apply false
    alias(libs.plugins.kotlin.android) apply false
}

// Every subproject is one plugin APK. Its name selects the Go module
// (../<name>), the package (org.asterisk.zcc.abox.plugin.<name>), the
// plugin id (<name>-plugin) and the executable (lib<name>.so).
val supportedAbis = listOf("arm64-v8a", "armeabi-v7a", "x86", "x86_64")
val repositoryRoot: Directory = layout.projectDirectory.dir("..")
val commonSources: Directory = layout.projectDirectory.dir("common/src/main")
val sharedProguardRules: RegularFile = layout.projectDirectory.file("proguard-rules.pro")

subprojects {
    apply(plugin = "com.android.application")

    val pluginName = name
    val pluginVersionName = providers.gradleProperty("${pluginName}VersionName").get()
    val pluginVersionCode = providers.gradleProperty("${pluginName}VersionCode").get().toInt()
    val goOutput: Provider<Directory> = layout.buildDirectory.dir("generated/goJniLibs")

    extensions.configure<ApplicationExtension> {
        namespace = "org.asterisk.zcc.abox.plugin.$pluginName"
        compileSdk {
            version = release(37) {
                minorApiLevel = 2
            }
        }

        compileOptions {
            sourceCompatibility = JavaVersion.VERSION_26
            targetCompatibility = JavaVersion.VERSION_26
        }

        defaultConfig {
            applicationId = "org.asterisk.zcc.abox.plugin.$pluginName"
            minSdk = 26
            targetSdk = 37
            versionCode = pluginVersionCode
            versionName = pluginVersionName
            manifestPlaceholders["pluginId"] = "$pluginName-plugin"
            manifestPlaceholders["pluginExecutable"] = "lib$pluginName.so"
        }

        splits {
            abi {
                isEnable = true
                reset()
                include(*supportedAbis.toTypedArray())
                isUniversalApk = true
            }
        }

        buildTypes {
            release {
                isMinifyEnabled = true
                isShrinkResources = true
                proguardFiles(
                    getDefaultProguardFile("proguard-android-optimize.txt"),
                    sharedProguardRules.asFile,
                )
            }
        }

        sourceSets {
            getByName("main") {
                manifest.srcFile(commonSources.file("AndroidManifest.xml").asFile)
                kotlin.directories.add(commonSources.dir("kotlin").asFile.absolutePath)
                jniLibs.directories.add(goOutput.get().asFile.absolutePath)
            }
        }

        packaging {
            jniLibs {
                // The core execs the binary from nativeLibraryDir, so it must be extracted.
                useLegacyPackaging = true
            }
        }

        lint {
            abortOnError = true
            checkReleaseBuilds = true
        }
    }

    // The executable is a Go program; scripts/build.py vendors dependencies and cross-compiles it.
    val buildGoPlugin = tasks.register<Exec>("buildGoPlugin") {
        group = "build"
        description = "Cross-compile the $pluginName Go plugin executable for every ABI."
        val python = providers.gradleProperty("python").orElse(
            if (System.getProperty("os.name").startsWith("Windows", ignoreCase = true)) "python" else "python3",
        )
        val module = repositoryRoot.dir(pluginName)
        inputs.files(
            repositoryRoot.file("scripts/build.py"),
            module.file("go.mod"),
            module.file("go.sum"),
            module.asFileTree.matching {
                include("*.go")
                exclude("*_test.go")
            },
        )
        inputs.property("versionName", pluginVersionName)
        outputs.dir(goOutput)
        workingDir(repositoryRoot.asFile)
        executable(python.get())
        args(
            "scripts/build.py", "build",
            "--plugin", pluginName,
            "--out", goOutput.get().asFile.absolutePath,
            "--version", pluginVersionName,
        )
    }

    tasks.configureEach {
        if (name.startsWith("merge") && name.endsWith("JniLibFolders")) {
            dependsOn(buildGoPlugin)
        }
    }
}
