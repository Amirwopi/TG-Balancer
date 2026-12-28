plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.android")
}

val appVersionName = providers.gradleProperty("TGBALANCER_VERSION").orElse("1.0.0").get()
val appVersionCode = providers.gradleProperty("TGBALANCER_VERSION_CODE").orElse("100").get().toInt()

android {
    namespace = "com.tgbalancer.app"
    compileSdk = 35

    defaultConfig {
        applicationId = "com.tgbalancer.app"
        minSdk = 24
        targetSdk = 35
        versionCode = appVersionCode
        versionName = appVersionName
    }

    buildTypes {
        release {
            isMinifyEnabled = false
            // Sign release builds with debug key by default when no release keystore is configured
            // so CI APKs can be installed directly on Android devices without manual apksigner steps.
            signingConfig = signingConfigs.getByName("debug")
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    kotlinOptions {
        jvmTarget = "17"
    }

    packaging {
        jniLibs {
            // Required on Android 10+ so native Go binary libtgbalancer.so is extracted
            // to nativeLibraryDir with executable permissions.
            useLegacyPackaging = true
        }
    }
}

dependencies {
    implementation("androidx.core:core-ktx:1.15.0")
    implementation("androidx.appcompat:appcompat:1.7.0")
    implementation("com.google.android.material:material:1.12.0")
}
