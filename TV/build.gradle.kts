plugins {
    id("com.android.application") version "8.13.0"
    id("org.jetbrains.kotlin.android") version "2.2.20"
}

val build = (System.getenv("GITHUB_RUN_NUMBER") ?: "1").toInt()

android {
    namespace = "sanctuary.tv"
    compileSdk = 36
    defaultConfig {
        applicationId = "sanctuary.tv"
        minSdk = 25 // Fire OS 6. Older ones don't trust the phone's certificate.
        targetSdk = 34
        versionCode = build
        versionName = "1.$build"
    }
    // Android only installs an update that's signed with the same key as the app it replaces, so the key has to stay
    // the same. It's only good for that: updates come from this repo, whoever can sign them.
    signingConfigs {
        create("tv") {
            storeFile = file("signing.p12")
            storeType = "PKCS12"
            storePassword = "sanctuary"
            keyAlias = "tv"
            keyPassword = "sanctuary"
        }
    }
    buildTypes {
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(getDefaultProguardFile("proguard-android-optimize.txt"), "proguard.pro")
            signingConfig = signingConfigs["tv"]
        }
    }
    buildFeatures { buildConfig = true }
    compileOptions { sourceCompatibility = JavaVersion.VERSION_17; targetCompatibility = JavaVersion.VERSION_17 }
    sourceSets["main"].assets.srcDir("../Sanctuary/Resources/Fonts") // the same fonts as the iPhone app
    lint { checkReleaseBuilds = false }
}

kotlin { compilerOptions { jvmTarget = org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17 } }

dependencies {
    implementation("androidx.core:core-ktx:1.16.0")
    implementation("androidx.recyclerview:recyclerview:1.4.0")
    implementation("androidx.media3:media3-exoplayer:1.8.0")
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.10.2")
    implementation("com.google.zxing:core:3.5.3")
}
